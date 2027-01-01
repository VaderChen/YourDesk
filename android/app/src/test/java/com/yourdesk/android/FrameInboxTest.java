package com.yourdesk.android;

import static org.junit.Assert.*;
import java.nio.ByteBuffer;
import java.util.ArrayDeque;
import java.util.concurrent.atomic.AtomicInteger;
import org.junit.Test;

public class FrameInboxTest {
  /** 與核心的 enqueueSessionFrame 相同：佇列空著才直接交付，收不下就排入佇列並通知。 */
  private static final class Core {
    final ArrayDeque<byte[]> queue = new ArrayDeque<>();
    final AtomicInteger reads = new AtomicInteger();
    FrameInbox inbox;
    Runnable beforeRead = () -> {}, afterRead = () -> {};
    byte[] read() {
      reads.incrementAndGet();
      Runnable before = beforeRead, after = afterRead;
      beforeRead = afterRead = () -> {};
      before.run();
      byte[] data = take();
      after.run();
      return data;
    }
    private synchronized byte[] take() { return queue.poll(); }
    private synchronized boolean empty() { return queue.isEmpty(); }
    private synchronized void add(byte[] data) { queue.add(data); }
    void send(byte[] data) {
      if (empty() && inbox.offer(data)) return;
      add(data);
      inbox.stateChanged();
    }
  }
  private static Core core() {
    Core core = new Core();
    core.inbox = new FrameInbox(core::read);
    return core;
  }
  private static byte[] frame(int sequence) { return ByteBuffer.allocate(4).putInt(sequence).array(); }
  private static int sequence(byte[] data) { return ByteBuffer.wrap(data).getInt(); }

  @Test public void playbackDoesNotReadTheCore() {
    Core core = core();
    assertTrue(core.inbox.takeChanged());
    assertNull(core.inbox.next());
    assertEquals("開始接收前的佇列要讀過一次", 1, core.reads.get());
    for (int i = 1; i <= 100; i++) {
      core.send(frame(i));
      assertTrue(core.inbox.hasMore());
      assertEquals(i, sequence(core.inbox.next()));
      assertNull(core.inbox.next());
      assertFalse(core.inbox.hasMore());
    }
    assertEquals(1, core.reads.get());
    assertFalse("一般影格不需要重新查詢狀態", core.inbox.takeChanged());
  }

  @Test public void readsFramesQueuedBeforeListening() {
    Core core = core();
    core.queue.add(frame(1)); core.queue.add(frame(2));
    core.send(frame(3));
    for (int i = 1; i <= 3; i++) assertEquals(i, sequence(core.inbox.next()));
    assertNull(core.inbox.next());
  }

  @Test public void overflowStaysInTheCoreAndKeepsOrder() {
    Core core = core();
    assertNull(core.inbox.next());
    core.inbox.takeChanged();
    for (int i = 1; i <= 10; i++) core.send(frame(i));
    assertEquals(10 - FrameInbox.MAX_FRAMES, core.queue.size());
    assertTrue(core.inbox.takeChanged());
    for (int i = 1; i <= 10; i++) assertEquals(i, sequence(core.inbox.next()));
    assertNull(core.inbox.next());
    assertFalse(core.inbox.hasMore());
    int reads = core.reads.get();
    core.send(frame(11));
    assertEquals(11, sequence(core.inbox.next()));
    assertEquals("讀完後要恢復直接接收", reads, core.reads.get());
  }

  /** UI 執行緒正要讀取或剛讀完空的佇列時，影格成批抵達。 */
  @Test public void framesArrivingDuringTheReadKeepOrder() {
    for (boolean before : new boolean[]{true, false}) {
      Core core = core();
      Runnable burst = () -> { for (int i = 1; i <= FrameInbox.MAX_FRAMES + 3; i++) core.send(frame(i)); };
      if (before) core.beforeRead = burst; else core.afterRead = burst;
      int expected = 1;
      for (int tries = 0; expected <= FrameInbox.MAX_FRAMES + 3 && tries < 20; tries++) {
        assertTrue("仍有影格時不可停止讀取", core.inbox.hasMore());
        byte[] data = core.inbox.next();
        if (data != null) assertEquals(expected++, sequence(data));
      }
      assertEquals(FrameInbox.MAX_FRAMES + 4, expected);
      assertNull(core.inbox.next());
      assertFalse(core.inbox.hasMore());
    }
  }

  @Test public void limitsHeldBytesButAcceptsOneLargeFrame() {
    Core core = core();
    assertNull(core.inbox.next());
    byte[] large = new byte[FrameInbox.MAX_BYTES + 1];
    assertTrue(core.inbox.offer(large));
    assertFalse(core.inbox.offer(frame(2)));
    assertSame(large, core.inbox.next());
    assertTrue("取走後不可再計入已佔用的大小", core.inbox.offer(frame(2)));
    assertTrue(core.inbox.offer(frame(3)));
  }

  @Test public void keepsOrderWhileBothSidesRun() throws Exception {
    for (int round = 0; round < 20; round++) {
      Core core = core();
      int total = 20_000;
      Thread sender = new Thread(() -> {
        for (int i = 1; i <= total; i++) { core.send(frame(i)); if (i % 7 == 0) Thread.yield(); }
      });
      sender.start();
      int expected = 1;
      long deadline = System.nanoTime() + 20_000_000_000L;
      while (expected <= total) {
        byte[] data = core.inbox.hasMore() ? core.inbox.next() : null;
        if (data == null) { assertTrue("停在第 " + expected + " 張", System.nanoTime() < deadline); Thread.yield(); continue; }
        assertEquals(expected++, sequence(data));
      }
      sender.join();
      assertNull(core.inbox.next());
    }
  }
}
