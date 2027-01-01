package com.yourdesk.android.video;

import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaFormat;
import android.view.Surface;

import java.nio.ByteBuffer;
import java.util.Arrays;
import java.util.HashSet;
import java.util.Set;

/** 有界候選嘗試的 Surface decoder；所有方法由同一同步鎖保護。 */
public final class MediaCodecVideoDecoder implements AutoCloseable {
  private MediaCodec codec;
  private Surface surface;
  private String codecName;
  private int wireCodec;
  private int width;
  private int height;
  private byte[] csd0;
  private byte[] csd1;
  private long presentationUs;
  private boolean started;
  private boolean outputStarted, codecConfigPending, adaptivePlayback;
  private boolean awaitingKeyframe = true;
  private final Set<String> failedCandidates = new HashSet<>();
  private final boolean[] unavailableCodecs = new boolean[3];
  private int failedWireCodec;
  private int consecutiveFailures;
  private int inputMisses;
  private final MediaCodec.BufferInfo outputInfo = new MediaCodec.BufferInfo();
  private static volatile long refreshNanos = 16_666_667, leadNanos = 16_666_667;
  private long lastShown;
  private int pendingOutputs; // 已送入、尚未取得輸出的張數。

  /** 每次最多等這麼久取得輸出；解碼器一完成就返回，比稍後再詢問更早顯示。 */
  static final long OUTPUT_WAIT_US = 8_000;
  /** 輸入槽用完時每次等這麼久、最多試幾次；合計遠低於卡住的判定時間。 */
  private static final long INPUT_WAIT_US = 10_000;
  private static final int INPUT_TRIES = 10;

  /** >=0 為已顯示張數，-1 為失敗；0 時另查 needsKeyframe()，避免遺失相依幀後繼續。 */
  public synchronized int queue(EncodedVideoFrame frame, Surface target) {
    if (frame == null || target == null || !target.isValid()) return -1;
    if (unavailableCodecs[frame.codec]) { failedWireCodec = frame.codec; return -1; }
    boolean changed = !started || surface != target || frame.codec != wireCodec
        || width != frame.width || height != frame.height
        || !Arrays.equals(csd0, frame.csd0) || !Arrays.equals(csd1, frame.csd1);
    if (changed) { releaseCodec(); awaitingKeyframe = true; }
    if (awaitingKeyframe && !frame.keyframe) return 0;
    try {
      if (!started && !configure(target, frame)) return -1;
      // 首張輸出前 flush 可能清除 configure() 自動提交的 CSD；依 API 契約補送。
      if (codecConfigPending) {
        int configIndex = codec.dequeueInputBuffer(0);
        if (configIndex < 0) {
          if (++inputMisses >= 3) return failCurrentDecoder(frame.codec);
          return drain(0);
        }
        ByteBuffer config = codec.getInputBuffer(configIndex);
        int size = csd0.length + (csd1 == null ? 0 : csd1.length);
        if (config == null || config.capacity() < size) return failCurrentDecoder(frame.codec);
        config.clear(); config.put(csd0); if (csd1 != null) config.put(csd1);
        codec.queueInputBuffer(configIndex, 0, size, 0, MediaCodec.BUFFER_FLAG_CODEC_CONFIG);
        codecConfigPending = false;
      }
      int drained = 0, inputIndex = codec.dequeueInputBuffer(0);
      // 影格成批到達時輸入槽會暫時用完；先取走輸出讓解碼器繼續，比丟掉整條相依鏈、等下一張 IDR 好得多。
      for (int i = 0; inputIndex < 0 && i < INPUT_TRIES; i++) {
        drained += drain(0);
        inputIndex = codec.dequeueInputBuffer(INPUT_WAIT_US);
      }
      if (inputIndex < 0) {
        // queue 的呼叫者不會重送此 access unit；捨棄後必須從新 IDR 恢復。
        awaitingKeyframe = true;
        if (++inputMisses >= 3) return failCurrentDecoder(frame.codec);
        return drained + drain(0);
      }
      ByteBuffer input = codec.getInputBuffer(inputIndex);
      if (input == null || input.capacity() < frame.accessUnit.length) {
        // 已取得 input index 就擁有該槽；不能直接返回把它永久扣住。
        return failCurrentDecoder(frame.codec);
      }
      input.clear();
      input.put(frame.accessUnit);
      int flags = frame.keyframe ? MediaCodec.BUFFER_FLAG_KEY_FRAME : 0;
      codec.queueInputBuffer(inputIndex, 0, frame.accessUnit.length, presentationUs++, flags);
      awaitingKeyframe = false;
      inputMisses = 0;
      pendingOutputs++;
      int rendered = drained + drain(OUTPUT_WAIT_US);
      if (rendered > 0) consecutiveFailures = 0;
      return rendered;
    } catch (RuntimeException e) {
      return failCurrentDecoder(frame.codec);
    }
  }

  public synchronized int drainOutput(long waitUs) {
    if (!started || codec == null || pendingOutputs == 0) return 0;
    try {
      int rendered = drain(waitUs);
      if (rendered > 0) consecutiveFailures = 0;
      return rendered;
    } catch (RuntimeException e) {
      return failCurrentDecoder(wireCodec);
    }
  }

  public synchronized int consecutiveFailures() { return consecutiveFailures; }
  public synchronized boolean needsKeyframe() { return awaitingKeyframe; }
  /** 1／2 表示該 codec 的候選已耗盡，Activity 應撤回能力並重新協商；0 表示未耗盡。 */
  public synchronized int failedWireCodec() { return failedWireCodec; }

  private boolean configure(Surface target, EncodedVideoFrame frame) {
    String mime = frame.codec == 1 ? MediaFormat.MIMETYPE_VIDEO_AVC : MediaFormat.MIMETYPE_VIDEO_HEVC;
    MediaFormat format = MediaFormat.createVideoFormat(mime, frame.width, frame.height);
    format.setByteBuffer("csd-0", ByteBuffer.wrap(frame.csd0));
    if (frame.csd1 != null) format.setByteBuffer("csd-1", ByteBuffer.wrap(frame.csd1));
    format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, Math.max(1024 * 1024, frame.accessUnit.length));
    int profile = DecoderSupport.androidProfile(frame);
    if (profile >= 0) format.setInteger(MediaFormat.KEY_PROFILE, profile);
    for (String candidate : DecoderSupport.hardwareDecoders(mime, format)) {
      if (failedCandidates.contains(candidateKey(frame.codec, candidate))) continue;
      MediaCodec next = null;
      try {
        next = MediaCodec.createByCodecName(candidate);
        // 串流沒有 B 幀，但 H.264 的 SPS 不一定寫明，高通的解碼器會因此保留 4 張等待重新排序：畫面一直落後，
        // 靜止後最後幾次更新也不會出現。指定依解碼順序輸出；其他廠牌會忽略這個設定。
        if (candidate.startsWith("OMX.qcom.") || candidate.startsWith("c2.qti."))
          format.setInteger("vendor.qti-ext-dec-picture-order.enable", 1);
        next.configure(format, target, null, 0);
        next.start();
        try {
          adaptivePlayback = next.getCodecInfo().getCapabilitiesForType(mime)
              .isFeatureSupported(MediaCodecInfo.CodecCapabilities.FEATURE_AdaptivePlayback);
        } catch (RuntimeException unsupported) { adaptivePlayback = false; }
        codec = next;
        surface = target;
        codecName = candidate;
        wireCodec = frame.codec;
        width = frame.width;
        height = frame.height;
        csd0 = frame.csd0;
        csd1 = frame.csd1;
        presentationUs = 0;
        started = true;
        outputStarted = codecConfigPending = false;
        awaitingKeyframe = true;
        failedWireCodec = 0;
        return true;
      } catch (Exception ignored) {
        release(next);
        if (!target.isValid()) { awaitingKeyframe = true; return false; } // 畫面已被系統收回，不是解碼器的問題。
        failedCandidates.add(candidateKey(frame.codec, candidate));
      }
    }
    unavailableCodecs[frame.codec] = true;
    failedWireCodec = frame.codec;
    consecutiveFailures++;
    awaitingKeyframe = true;
    return false;
  }

  private int failCurrentDecoder(int failedCodec) {
    if (surface != null && !surface.isValid()) { // 同上；下一個畫面仍可使用同一個解碼器。
      releaseCodec();
      awaitingKeyframe = true;
      return -1;
    }
    if (codecName != null) failedCandidates.add(candidateKey(failedCodec, codecName));
    releaseCodec();
    awaitingKeyframe = true;
    consecutiveFailures++;
    // 下一張 keyframe 可試下一個候選；所有候選失敗才撤回 codec。
    String mime = failedCodec == 1 ? MediaFormat.MIMETYPE_VIDEO_AVC : MediaFormat.MIMETYPE_VIDEO_HEVC;
    boolean remaining = false;
    for (String candidate : DecoderSupport.hardwareDecoders(mime)) {
      if (!failedCandidates.contains(candidateKey(failedCodec, candidate))) { remaining = true; break; }
    }
    if (!remaining && failedCodec > 0) {
      unavailableCodecs[failedCodec] = true;
      failedWireCodec = failedCodec;
    }
    return -1;
  }

  /** 螢幕每秒更新的次數，以及影格要提前多久交給系統才趕得上顯示。 */
  public static void setDisplayTiming(float hertz, long deadlineNanos) {
    if (hertz < 20) return;
    refreshNanos = (long) (1e9 / hertz);
    leadNanos = Math.max(0, Math.min(deadlineNanos, 2 * refreshNanos));
  }

  /**
   * 影格顯示的時間。一定要指定，系統才會在同時有數張時捨棄較舊的；否則每次更新只顯示一張，積壓的影格會占住
   * 解碼器的緩衝區，接著連輸入都進不去。
   *
   * 解碼完成的時間落在螢幕更新的交界時，些微抖動就會讓兩張擠在同一次更新而少顯示一張，所以相鄰兩張至少隔
   * 一個週期；略短一點，抖動過去後會慢慢追回，追得太快又會回到交界。積壓超過一張時直接顯示最新的。
   * 合成器以「這次更新預計顯示的時間」判斷是否到期，比交出影格的時間晚 leadNanos；要求時間若不加上這一段，
   * 先後兩張都會被當成已到期，隔開也沒有作用。
   */
  private long showTime() {
    long earliest = System.nanoTime() + leadNanos, period = refreshNanos, next = lastShown + period - period / 256;
    if (next < earliest || next > earliest + period) next = earliest;
    return lastShown = next;
  }

  /** waitUs 是第一張輸出最多等多久。 */
  private int drain(long waitUs) {
    int rendered = 0;
    for (int i = 0; i < 8 && (pendingOutputs > 0 || i == 0); i++) {
      int output = codec.dequeueOutputBuffer(outputInfo, rendered == 0 ? waitUs : 0);
      if (output == MediaCodec.INFO_TRY_AGAIN_LATER) break;
      if (output == MediaCodec.INFO_OUTPUT_FORMAT_CHANGED) { outputStarted = true; continue; }
      if (output >= 0) {
        outputStarted = true;
        pendingOutputs = Math.max(0, pendingOutputs - 1);
        codec.releaseOutputBuffer(output, showTime());
        rendered++;
      }
    }
    return rendered;
  }

  /** 是否還有輸出可等；沒有時不必定期詢問。 */
  public synchronized boolean hasPendingOutput() { return pendingOutputs > 0; }

  public synchronized boolean isStarted() { return started; }
  public synchronized String backend() { return codecName == null ? "" : codecName; }
  /** 丟幀後保留已配置的同步 MediaCodec，等候新的 IDR。 */
  public synchronized void recover() {
    awaitingKeyframe = true;
    inputMisses = 0;
    if (codec == null || !started) return;
    // Surface + adaptive playback 允許直接從新 IDR 接續，無須 flush。
    // 避免每次短暫丟幀都清空硬體尚未呈現的有效輸出；不支援者依 API 契約 flush。
    if (adaptivePlayback) return;
    try { codec.flush(); pendingOutputs = 0; codecConfigPending |= !outputStarted; }
    catch (RuntimeException error) { failCurrentDecoder(wireCodec); }
  }
  /** Surface 重建不清除候選黑名單，防止反覆碰到同一個壞 decoder。 */
  public synchronized void reset() { releaseCodec(); awaitingKeyframe = true; }
  public synchronized void resetSession() {
    reset();
    failedCandidates.clear();
    Arrays.fill(unavailableCodecs, false);
    failedWireCodec = consecutiveFailures = 0;
  }
  @Override public synchronized void close() { resetSession(); }

  private void releaseCodec() {
    release(codec);
    codec = null;
    surface = null;
    codecName = null;
    csd0 = csd1 = null;
    wireCodec = width = height = inputMisses = pendingOutputs = 0;
    presentationUs = 0;
    started = false;
    outputStarted = codecConfigPending = adaptivePlayback = false;
  }

  private static void release(MediaCodec codec) {
    if (codec == null) return;
    try { codec.stop(); } catch (Exception ignored) { }
    try { codec.release(); } catch (Exception ignored) { }
  }

  private static String candidateKey(int codec, String name) { return codec + ":" + name; }
}
