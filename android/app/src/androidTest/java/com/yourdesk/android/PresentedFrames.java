package com.yourdesk.android;

import android.app.UiAutomation;
import android.os.ParcelFileDescriptor;
import android.os.SystemClock;
import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.atomic.AtomicInteger;

/** 由系統合成器讀取影片每張影格真正顯示的時間；不可只以收到封包或解碼器名稱判定成功。 */
final class PresentedFrames {
  final AtomicInteger count = new AtomicInteger();
  private final List<Long> times = new ArrayList<>(); // 奈秒，與 System.nanoTime() 相同的時鐘。
  private final UiAutomation automation;
  private final String owner;
  private List<String> layers = new ArrayList<>();
  private long last = System.nanoTime(), listed;

  PresentedFrames(UiAutomation automation, String owner) { this.automation = automation; this.owner = owner; }

  /** 持續更新 count，直到測試程序結束。 */
  PresentedFrames watch() {
    Thread thread = new Thread(() -> { while (true) { sample(); SystemClock.sleep(200); } }, "YourDesk-test-presented");
    thread.setDaemon(true); thread.start();
    return this;
  }

  /** 系統只保留最近 128 張，連續播放時至少每秒呼叫一次。 */
  synchronized void sample() {
    try {
      // Surface 重建後圖層名稱的編號會改變。
      if (SystemClock.elapsedRealtime() - listed > 1000) {
        layers = new ArrayList<>();
        for (String layer : shell("dumpsys SurfaceFlinger --list").split("\n"))
          if (layer.startsWith("SurfaceView") && layer.contains(owner + "/")) layers.add(layer.trim());
        listed = SystemClock.elapsedRealtime();
      }
      long newest = last;
      for (String layer : layers) {
        for (String line : shell("dumpsys SurfaceFlinger --latency '" + layer + "'").split("\n")) {
          String[] fields = line.trim().split("\\s+");
          if (fields.length != 3) continue;
          long shown = Long.parseLong(fields[1]);
          if (shown <= last || shown == Long.MAX_VALUE) continue;
          times.add(shown); count.incrementAndGet(); newest = Math.max(newest, shown);
        }
      }
      last = newest;
    } catch (Exception error) { throw new AssertionError(error); }
  }

  /** 由 begin 起顯示的張數、最長間隔（毫秒）與超過 200 毫秒的次數。 */
  synchronized long[] since(long begin) {
    java.util.Collections.sort(times);
    long previous = begin, longest = 0, stalls = 0, frames = 0;
    for (long time : times) {
      if (time < begin) continue;
      long gap = (time - previous) / 1_000_000;
      longest = Math.max(longest, gap); if (gap > 200) stalls++;
      previous = time; frames++;
    }
    return new long[]{frames, longest, stalls};
  }

  /** executeShellCommand 直接以空白切開，不處理引號；整段改以八進位傳送。 */
  private String shell(String script) throws Exception {
    StringBuilder octal = new StringBuilder();
    for (byte b : script.getBytes(StandardCharsets.UTF_8)) octal.append(String.format(java.util.Locale.ROOT, "\\%03o", b & 255));
    try (ParcelFileDescriptor descriptor = automation.executeShellCommand("sh -c eval${IFS}\"$(printf${IFS}'" + octal + "')\"");
         InputStream input = new ParcelFileDescriptor.AutoCloseInputStream(descriptor)) {
      ByteArrayOutputStream output = new ByteArrayOutputStream(); byte[] chunk = new byte[8192];
      for (int n; (n = input.read(chunk)) > 0;) output.write(chunk, 0, n);
      return output.toString("UTF-8");
    }
  }
}
