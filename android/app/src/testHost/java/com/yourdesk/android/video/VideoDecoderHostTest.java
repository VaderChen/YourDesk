package com.yourdesk.android.video;

import android.media.MediaCodec;
import android.media.MediaCodecInfo;
import android.media.MediaCodecList;
import android.media.MediaFormat;
import android.os.Build;
import android.view.Surface;

import java.io.ByteArrayOutputStream;
import java.nio.ByteBuffer;
import java.nio.file.Files;
import java.nio.file.Path;
import java.util.Arrays;
import java.util.Random;

/** JVM regression tests of real application classes with explicit Android API fakes, not device decoding. */
public final class VideoDecoderHostTest {
  private static int assertions;
  private static final byte[] SPS = {0x67, 100, 0, 40}, PPS = {0x68, 1}, IDR = {0x65, 1}, DELTA = {0x41, 1};
  public static void main(String[] args) throws Exception {
    avcAndHevcCsd();
    parserBoundsAndMalformed();
    parserBufferOwnership();
    fixture(Files.readAllBytes(Path.of(args[0])));
    advertisedPaths();
    formatFilteringAndCandidateFallback();
    bufferOwnershipAndBoundedFailure();
    resetAndKeyframeRecovery();
    recoveryPreservesCodecAndResubmitsEarlyConfiguration();
    adaptiveRecoveryWaitsForIdrWithoutFlushing();
    burstWaitsForInputInsteadOfDroppingReferences();
    lostSurfaceKeepsDecoderCandidate();
    delayedOutputIsTracked();
    framesAreSpacedWithoutFallingBehind();
    qualcommOutputsInDecodeOrder();
    parserFuzz();
    largeAccessUnitStress();
    System.out.println("VideoDecoderHostTest PASS: " + assertions + " assertions (API fakes, no hardware decode)");
  }

  private static void adaptiveRecoveryWaitsForIdrWithoutFlushing() {
    resetFakes();
    MediaCodecInfo info=info("vendor.avc", "video/avc", true);info.adaptivePlayback=true;
    MediaCodecList.infos=new MediaCodecInfo[]{info};
    try(MediaCodecVideoDecoder decoder=new MediaCodecVideoDecoder()) {
      Surface surface=new Surface();
      check(decoder.queue(frame(true),surface)==1,"adaptive initial output");
      MediaCodec codec=MediaCodec.instances.get(0);
      decoder.recover();
      check(decoder.needsKeyframe() && codec.flushes==0 && !codec.released,"adaptive recovery preserves valid native output");
      check(decoder.queue(frame(false),surface)==0,"adaptive recovery rejects dependent frame");
      check(decoder.queue(frame(true),surface)==1 && codec.configurations==0,"adaptive IDR resumes without flushing or resending CSD");
    }
  }

  /** 影格成批到達時輸入槽會暫時用完；稍等即可，不可丟掉相依鏈。輸出必須指定時間，系統才會捨棄過期的影格。 */
  private static void burstWaitsForInputInsteadOfDroppingReferences() {
    resetFakes();
    MediaCodecList.infos = new MediaCodecInfo[]{info("vendor.avc", "video/avc", true)};
    MediaCodec.Plan plan = plan("vendor.avc");
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      Surface surface = new Surface();
      int shown = decoder.queue(frame(true), surface);
      for (int i = 0; i < 20; i++) { plan.busyInputs = 3; shown += decoder.queue(frame(false), surface); }
      MediaCodec codec = MediaCodec.instances.get(0);
      check(shown == 21 && codec.queued == 21 && !decoder.needsKeyframe(), "busy input keeps every dependent frame");
      check(codec.untimed == 0, "every output carries a presentation time");
      check(!decoder.hasPendingOutput(), "nothing left to poll after every output is taken");
    }
  }

  /** 兩張幾乎同時完成時要分在兩次螢幕更新；積壓更多時直接跟上，不可愈排愈晚。 */
  private static void framesAreSpacedWithoutFallingBehind() {
    resetFakes();
    MediaCodecList.infos = new MediaCodecInfo[]{info("vendor.avc", "video/avc", true)};
    MediaCodecVideoDecoder.setDisplayTiming(20, 30_000_000); // 週期放大為 50 毫秒，不受測試機器的排程影響。
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      Surface surface = new Surface();
      long begin = System.nanoTime();
      for (int i = 0; i < 20; i++) decoder.queue(frame(i == 0), surface);
      java.util.ArrayList<Long> times = MediaCodec.instances.get(0).times;
      long gap = times.get(1) - times.get(0), end = System.nanoTime();
      check(gap > 48_000_000 && gap <= 50_000_000, "adjacent frames use separate refreshes: " + gap);
      for (long time : times) {
        check(time >= begin + 30_000_000, "requested time allows for the compositor deadline");
        check(time <= end + 80_000_000, "burst never schedules beyond one refresh");
      }
    } finally { MediaCodecVideoDecoder.setDisplayTiming(60, 16_666_667); }
  }

  /** 高通解碼器預設保留數張等待重新排序，靜止後最後幾次更新不會出現。 */
  private static void qualcommOutputsInDecodeOrder() {
    for (String name : new String[]{"OMX.qcom.video.decoder.avc", "c2.qti.avc.decoder", "OMX.Exynos.avc.dec"}) {
      resetFakes();
      MediaCodecList.infos = new MediaCodecInfo[]{info(name, "video/avc", true)};
      try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
        check(decoder.queue(frame(true), new Surface()) == 1, name + " starts");
        check(MediaCodec.instances.get(0).configured.containsKey("vendor.qti-ext-dec-picture-order.enable") != name.contains("Exynos"),
            name + " decode-order output");
      }
    }
  }

  /** 有些解碼器要收到後面幾張才輸出；仍要知道還有輸出可取，重設後則不再等待。 */
  private static void delayedOutputIsTracked() {
    resetFakes();
    MediaCodecList.infos = new MediaCodecInfo[]{info("late", "video/avc", true)};
    plan("late").outputDelay = 4;
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      Surface surface = new Surface();
      int shown = decoder.queue(frame(true), surface);
      for (int i = 1; i < 200; i++) shown += decoder.queue(frame(false), surface);
      check(shown == 196 && decoder.hasPendingOutput(), "delayed decoder still shows every available frame");
      decoder.reset();
      check(!decoder.hasPendingOutput(), "reset forgets frames that will never arrive");
    }
  }

  /** 系統收回 Surface 造成的錯誤與解碼器無關，換上新的 Surface 後仍要能用同一個解碼器。 */
  private static void lostSurfaceKeepsDecoderCandidate() {
    resetFakes();
    MediaCodecList.infos = new MediaCodecInfo[]{info("only", "video/avc", true)};
    MediaCodec.Plan plan = plan("only");
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      plan.losesSurface = plan.configureThrows = true;
      decoder.queue(frame(true), new Surface());
      check(decoder.failedWireCodec() == 0 && decoder.needsKeyframe(), "configure on a lost Surface is not a codec failure");
      plan.configureThrows = false;
      Surface surface = new Surface();
      check(decoder.queue(frame(true), surface) == 1, "same candidate starts on the next Surface");
      plan.drainThrows = true;
      decoder.queue(frame(false), surface);
      check(decoder.failedWireCodec() == 0 && decoder.consecutiveFailures() == 0, "losing the Surface while playing is not a codec failure");
      plan.drainThrows = false;
      check(decoder.queue(frame(true), new Surface()) == 1 && "only".equals(decoder.backend()), "playback resumes after the Surface returns");
    }
  }

  private static void recoveryPreservesCodecAndResubmitsEarlyConfiguration() {
    resetFakes();
    MediaCodecList.infos = new MediaCodecInfo[]{info("vendor.avc", "video/avc", true)};
    MediaCodec.Plan plan = new MediaCodec.Plan(); plan.inputUnavailable = true;
    MediaCodec.plans.put("vendor.avc", plan);
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      Surface surface = new Surface();
      check(decoder.queue(frame(true), surface) == 0, "initial input unavailable");
      MediaCodec codec = MediaCodec.instances.get(0);
      decoder.recover();
      check(codec.flushes == 1 && !codec.released && decoder.isStarted(), "recovery preserves configured hardware");
      check(decoder.queue(frame(false), surface) == 0, "recovery rejects dependent frame");
      plan.inputUnavailable = false;
      check(decoder.queue(frame(true), surface) == 1, "new IDR resumes rendering");
      check(codec.configurations == 1 && MediaCodec.instances.size() == 1, "early flush resubmits CSD without reconfiguration");
      decoder.recover();
      check(decoder.queue(frame(true), surface) == 1 && codec.configurations == 1, "running recovery reuses known configuration");
    }
  }

  private static void avcAndHevcCsd() {
    EncodedVideoFrame avc = frame(true);
    check(avc != null && avc.keyframe && avc.profileIdc == 100, "AVC IDR/profile parsed");
    equal(avc.csd0, annex(SPS), "AVC SPS starts with Annex B code");
    equal(avc.csd1, annex(PPS), "AVC PPS starts with Annex B code");
    equal(avc.accessUnit, annex(SPS, PPS, IDR), "AU contains one copy of parameter sets");
    byte[] vps = {0x40, 1, 1}, sps = {0x42, 1, 1, 2}, pps = {0x44, 1, 1}, irap = {0x26, 1, 1};
    EncodedVideoFrame hevc = EncodedVideoFrame.parse(2, 1920, 1080, wire(3, vps, sps, pps, irap), false);
    check(hevc != null && hevc.keyframe && hevc.profileIdc == 2, "HEVC IDR/profile parsed");
    equal(hevc.csd0, annex(vps, sps, pps), "HEVC all parameters in one csd-0");
    check(hevc.csd1 == null, "HEVC must not use csd-1");
    check(!EncodedVideoFrame.parse(1, 1920, 1080, wire(2, SPS, PPS, DELTA), true).keyframe,
        "keyframe hint cannot turn a delta into an IDR");
    for (int type = 16; type <= 21; type++) {
      hevc = EncodedVideoFrame.parse(2, 1920, 1080,
          wire(3, vps, sps, pps, new byte[]{(byte) (type << 1), 1, 1}), false);
      check(hevc != null && hevc.keyframe, "HEVC random-access type " + type);
    }
  }

  private static void parserBoundsAndMalformed() {
    byte[] valid = wire(2, SPS, PPS, IDR);
    check(EncodedVideoFrame.parse(3, 1920, 1080, valid, true) == null, "unknown codec");
    check(EncodedVideoFrame.parse(1, 8193, 1080, valid, true) == null, "dimension bound");
    check(EncodedVideoFrame.parse(1, 8192, 8192, valid, true) == null, "pixel bound");
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, PPS, SPS, IDR), true) == null, "wrong parameter order");
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, SPS, PPS), true) == null, "no picture");
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, SPS, PPS, new byte[]{(byte) 0xe5}), true) == null,
        "forbidden NAL bit");
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, new byte[]{0x67}, PPS, IDR), true) == null,
        "truncated SPS");
    byte[] tooLargeParameter = new byte[65537]; tooLargeParameter[0] = 0x67;
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, tooLargeParameter, PPS, IDR), true) == null,
        "parameter byte budget");
    for (int i = 0; i < valid.length; i++) {
      check(EncodedVideoFrame.parse(1, 1, 1, Arrays.copyOf(valid, i), true) == null,
          "truncated wire at " + i);
    }
    byte[] malformed = valid.clone(); Arrays.fill(malformed, 1, 5, (byte) 0xff);
    check(EncodedVideoFrame.parse(1, 1, 1, malformed, true) == null, "negative length");
    byte[][] many = new byte[4097][];
    many[0] = SPS; many[1] = PPS; Arrays.fill(many, 2, many.length, IDR);
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, many), true) == null, "NAL count budget");
    check(EncodedVideoFrame.parse(1, 1, 1, wire(2, Arrays.copyOf(many, 4096)), true) != null,
        "exact NAL count limit remains accepted");
  }

  private static void parserBufferOwnership() {
    for (int codec : new int[]{1, 2}) {
      byte[][] nals = codec == 1 ? new byte[][]{SPS, PPS, IDR}
          : new byte[][]{{0x40, 1, 1}, {0x42, 1, 1, 2}, {0x44, 1, 1}, {0x26, 1, 1}};
      byte[] payload = wire(nals.length - 1, nals), original = payload.clone();
      byte[] expected = annex(nals);
      EncodedVideoFrame parsed = EncodedVideoFrame.parse(codec, 1920, 1080, payload, false);
      check(parsed != null, "owned frame parsed for codec " + codec);
      equal(payload, original, "parser does not overwrite caller's wire lengths");
      byte[] csd0 = parsed.csd0.clone(), csd1 = parsed.csd1 == null ? null : parsed.csd1.clone();
      Arrays.fill(payload, (byte) 0);
      equal(parsed.accessUnit, expected, "AU survives caller buffer reuse");
      equal(parsed.csd0, csd0, "csd-0 survives caller buffer reuse");
      if (csd1 != null) equal(parsed.csd1, csd1, "csd-1 survives caller buffer reuse");
      Arrays.fill(parsed.csd0, (byte) 0);
      if (parsed.csd1 != null) Arrays.fill(parsed.csd1, (byte) 0);
      equal(parsed.accessUnit, expected, "CSD storage remains independent of AU");
    }
  }

  private static void fixture(byte[] payload) {
    EncodedVideoFrame frame = EncodedVideoFrame.parse(1, 1920, 1080, payload, true);
    check(frame != null && frame.keyframe, "real 1080p fixture remains parseable");
    check(frame.csd0.length == 26 && frame.csd1.length == 9, "real SPS/PPS lengths plus start code");
    check(frame.accessUnit.length == payload.length - 1, "no AU duplication");
  }

  private static void advertisedPaths() {
    resetFakes();
    MediaCodecList.infos = new MediaCodecInfo[]{info("c2.android.avc", "video/avc", false),
        info("vendor.hevc", "video/hevc", true)};
    equal(DecoderSupport.supportedWireCodecs(), new byte[]{0, 2}, "do not advertise software-only AVC");
    equal(DecoderSupport.hardwareWireCodecs(), new byte[]{2}, "hardware preference matches playback");
    Build.VERSION.SDK_INT = 28;
    MediaCodecList.infos = new MediaCodecInfo[]{info("OMX.google.avc.decoder", "video/avc", false),
        info("c2.android.hevc.decoder", "video/hevc", false)};
    equal(DecoderSupport.supportedWireCodecs(), new byte[]{0}, "legacy software names excluded");
    Build.VERSION.SDK_INT = 35;
    MediaCodecInfo broken = info("broken", "video/avc", true); broken.descriptorThrows = true;
    MediaCodecList.infos = new MediaCodecInfo[]{broken, info("good", "video/avc", true)};
    check("good".equals(DecoderSupport.findHardwareDecoder("video/avc")), "bad descriptor cannot hide others");
  }

  private static void formatFilteringAndCandidateFallback() {
    resetFakes();
    MediaCodecInfo small = info("small", "video/avc", true); small.maxWidth = 640;
    MediaCodecInfo baseline = info("baseline", "video/avc", true); baseline.onlyProfile = 1;
    MediaCodecList.infos = new MediaCodecInfo[]{small, baseline, info("broken", "video/avc", true),
        info("good", "video/avc", true)};
    plan("broken").configureThrows = true;
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      check(decoder.queue(frame(true), new Surface()) == 1, "try next valid hardware candidate");
      check("good".equals(decoder.backend()), "working candidate selected");
      check(MediaCodec.instances.size() == 2, "unsupported size/profile never instantiated");
      check(MediaCodec.instances.get(0).released, "failed configure released");
      MediaFormat format = MediaCodec.instances.get(1).configured;
      equal(bytes(format.getByteBuffer("csd-0")), annex(SPS), "actual configure gets Annex B");
      check(format.getInteger(MediaFormat.KEY_PROFILE) == 8, "actual configure gets High profile");
      check(format.getInteger(MediaFormat.KEY_MAX_INPUT_SIZE) >= frame(true).accessUnit.length,
          "max input size covers initial access unit");
      check(!format.containsKey("csd-2"), "never invent csd-2");
    }
    check(MediaCodec.instances.get(1).released, "close releases active decoder");
  }

  private static void bufferOwnershipAndBoundedFailure() {
    for (String failure : new String[]{"small", "null", "queue", "drain", "starved"}) {
      resetFakes(); MediaCodecList.infos = new MediaCodecInfo[]{info("bad", "video/avc", true)};
      MediaCodec.Plan plan = plan("bad");
      plan.capacity = failure.equals("small") ? 1 : 1024;
      plan.inputNull = failure.equals("null"); plan.queueThrows = failure.equals("queue");
      plan.drainThrows = failure.equals("drain"); plan.inputUnavailable = failure.equals("starved");
      MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder(); Surface surface = new Surface();
      int result = decoder.queue(frame(true), surface);
      if (failure.equals("starved")) {
        check(result == 0 && decoder.needsKeyframe(), "starvation requests fresh IDR");
        decoder.queue(frame(true), surface); result = decoder.queue(frame(true), surface);
      }
      check(result == -1 && decoder.failedWireCodec() == 1, failure + " requests negotiation fallback");
      check(MediaCodec.instances.get(0).released && !MediaCodec.instances.get(0).ownsInput,
          failure + " returns all input ownership by releasing codec");
      check(decoder.consecutiveFailures() == 1, failure + " does not reset failure count while releasing");
      decoder.reset();
      for (int i = 0; i < 100; i++) decoder.queue(frame(true), surface);
      check(MediaCodec.instances.size() == 1, failure + " cannot retry same failed decoder indefinitely");
      decoder.resetSession(); plan.capacity = 1024; plan.inputNull = plan.queueThrows = plan.drainThrows = plan.inputUnavailable = false;
      check(decoder.queue(frame(true), surface) == 1, failure + " new session may retry candidate");
      decoder.close();
    }
  }

  private static void resetAndKeyframeRecovery() {
    resetFakes(); MediaCodecList.infos = new MediaCodecInfo[]{info("first", "video/avc", true), info("second", "video/avc", true)};
    plan("first").capacity = 1;
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      Surface surface = new Surface();
      check(decoder.queue(frame(true), surface) == -1 && decoder.failedWireCodec() == 0,
          "runtime failure leaves untried candidate available");
      check(decoder.queue(frame(false), surface) == 0 && decoder.needsKeyframe(), "drop delta after failure");
      check(decoder.queue(frame(true), surface) == 1 && "second".equals(decoder.backend()), "IDR chooses next candidate");
      decoder.reset();
      check(decoder.queue(frame(false), surface) == 0 && decoder.needsKeyframe(), "Surface reset requires fresh IDR");
      check(MediaCodec.instances.size() == 2, "delta cannot start a decoder");
      check(decoder.queue(frame(true), surface) == 1, "IDR restores Surface");
      byte[] newSps = SPS.clone(); newSps[3] = 41;
      EncodedVideoFrame changed = EncodedVideoFrame.parse(1, 1920, 1080, wire(2, newSps, PPS, DELTA), false);
      check(decoder.queue(changed, surface) == 0 && decoder.needsKeyframe(), "CSD change on delta cannot reuse decoder");
    }
  }

  private static void parserFuzz() {
    Random random = new Random(20260920);
    for (int i = 0; i < 10000; i++) {
      byte[] payload = new byte[random.nextInt(2048)]; random.nextBytes(payload);
      EncodedVideoFrame f = EncodedVideoFrame.parse(1 + (i & 1), 1920, 1080, payload, true);
      check(f == null || f.accessUnit.length <= payload.length, "malformed packet remains bounded");
    }
  }
  private static void largeAccessUnitStress() {
    resetFakes(); MediaCodecList.infos = new MediaCodecInfo[]{info("large", "video/avc", true)};
    byte[] picture = new byte[1024 * 1024]; picture[0] = 0x65;
    byte[] payload = wire(2, SPS, PPS, picture);
    plan("large").capacity = payload.length;
    try (MediaCodecVideoDecoder decoder = new MediaCodecVideoDecoder()) {
      Surface surface = new Surface();
      for (int i = 0; i < 512; i++) {
        EncodedVideoFrame frame = EncodedVideoFrame.parse(1, 1920, 1080, payload, true);
        check(frame != null && decoder.queue(frame, surface) == 1, "512 MiB repeated access-unit stress");
      }
      check(MediaCodec.instances.size() == 1 && !MediaCodec.instances.get(0).ownsInput,
          "stress reuses one codec without leaked slots");
    }
    byte[] oversized = new byte[EncodedVideoFrame.MAX_INPUT_BYTES + 1];
    check(EncodedVideoFrame.parse(1, 1920, 1080, oversized, true) == null,
        "oversized access unit rejected before parser allocation");
  }
  private static EncodedVideoFrame frame(boolean idr) {
    return EncodedVideoFrame.parse(1, 1920, 1080, wire(2, SPS, PPS, idr ? IDR : DELTA), idr);
  }
  private static MediaCodecInfo info(String name, String mime, boolean hardware) { return new MediaCodecInfo(name, mime, hardware); }
  private static MediaCodec.Plan plan(String name) { return MediaCodec.plans.computeIfAbsent(name, k -> new MediaCodec.Plan()); }
  private static void resetFakes() { MediaCodec.instances.clear(); MediaCodec.plans.clear(); Build.VERSION.SDK_INT = 35; }
  private static byte[] bytes(ByteBuffer source) { ByteBuffer b = source.duplicate(); byte[] result = new byte[b.remaining()]; b.get(result); return result; }
  private static byte[] wire(int count, byte[]... nals) {
    ByteArrayOutputStream out = new ByteArrayOutputStream(); out.write(count);
    for (byte[] nal : nals) { out.write((nal.length >>> 24) & 255); out.write((nal.length >>> 16) & 255);
      out.write((nal.length >>> 8) & 255); out.write(nal.length & 255); out.write(nal, 0, nal.length); }
    return out.toByteArray();
  }
  private static byte[] annex(byte[]... nals) {
    ByteArrayOutputStream out = new ByteArrayOutputStream();
    for (byte[] nal : nals) { out.write(0); out.write(0); out.write(0); out.write(1); out.write(nal, 0, nal.length); }
    return out.toByteArray();
  }
  private static void equal(byte[] actual, byte[] expected, String message) { check(Arrays.equals(actual, expected), message); }
  private static void check(boolean ok, String message) { assertions++; if (!ok) throw new AssertionError(message); }
}
