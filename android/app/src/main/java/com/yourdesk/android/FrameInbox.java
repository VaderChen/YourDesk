package com.yourdesk.android;

import java.util.ArrayDeque;

/**
 * 核心收到影格時直接交來，由 UI 執行緒依序取用。
 *
 * Java 每呼叫一次 Go，Go 的監控執行緒就會忙碌約 10 毫秒，所以平時不反向讀取；
 * 只有收不下、影格改留在核心的佇列時才使用 source，讀完後恢復直接接收。
 */
final class FrameInbox {
  interface Source { byte[] read(); }
  static final int MAX_FRAMES = 4;
  static final int MAX_BYTES = 4 * 1024 * 1024;

  private final Source source;
  private final ArrayDeque<byte[]> frames = new ArrayDeque<>(MAX_FRAMES);
  private int bytes;
  // 開始接收之前，核心的佇列可能已有影格與狀態。
  private boolean queued = true, changed = true;
  private long changes;

  FrameInbox(Source source) { this.source = source; }

  /** 由核心的接收執行緒呼叫。回傳 false 時影格留在核心的佇列，核心隨後會通知 stateChanged。 */
  synchronized boolean offer(byte[] data) {
    if (queued || frames.size() >= MAX_FRAMES || (!frames.isEmpty() && bytes + data.length > MAX_BYTES)) return false;
    frames.addLast(data);
    bytes += data.length;
    return true;
  }

  /** 核心的佇列有影格，或有其他狀態要重新查詢。 */
  synchronized void stateChanged() { queued = changed = true; changes++; }

  /** 上次呼叫之後是否有狀態改變。 */
  synchronized boolean takeChanged() {
    boolean result = changed;
    changed = false;
    return result;
  }

  /** 是否還有影格可取；核心的佇列要讀過才知道，因此也算在內。 */
  synchronized boolean hasMore() { return queued || !frames.isEmpty(); }

  /** 取得下一張影格，沒有時回傳 null。只能由 UI 執行緒呼叫；讀取核心時不持有鎖。 */
  byte[] next() {
    long seen;
    synchronized (this) {
      byte[] data = frames.pollFirst();
      if (data != null) { bytes -= data.length; return data; }
      if (!queued) return null;
      seen = changes;
    }
    // 讀取期間仍不直接接收，否則這時抵達的影格會被較晚進入核心佇列的影格超前。
    byte[] data = source.read();
    if (data != null && data.length > 0) return data;
    // 讀取期間又有影格進入佇列時，要再讀一次才能恢復直接接收。
    synchronized (this) { if (changes == seen) queued = false; }
    return null;
  }
}
