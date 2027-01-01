package com.yourdesk.android;

import static org.junit.Assert.*;
import java.nio.ByteBuffer;
import org.junit.Test;

public class FramePacketTest {
  /** 與 android/core 的 TestReadFrameLayout 使用同一組位元組，兩端格式不同時其中一邊會失敗。 */
  private static byte[] wire() {
    byte[] data = new byte[32];
    for (int i = 0; i < 8; i++) data[i] = (byte) (i + 1);
    data[11] = 2; data[14] = 7; data[15] = (byte) 128; data[18] = 4; data[19] = 56;
    data[23] = 16; data[27] = 32; data[28] = 1; data[29] = 1; data[30] = (byte) 0xaa; data[31] = (byte) 0xbb;
    return data;
  }
  @Test public void readsTheCoreLayout() {
    FramePacket packet = FramePacket.parse(wire());
    assertEquals(0x0102030405060708L, packet.sequence);
    assertEquals(2, packet.display);
    assertEquals(1920, packet.width); assertEquals(1080, packet.height);
    assertEquals(16, packet.x); assertEquals(32, packet.y);
    assertEquals(1, packet.codec); assertTrue(packet.keyframe);
    assertEquals(2, packet.size()); assertEquals((byte) 0xaa, packet.data[FramePacket.HEADER_BYTES]);
  }
  @Test public void rejectsMalformedFrames() {
    assertNull(FramePacket.parse(null));
    assertNull(FramePacket.parse(new byte[0]));
    assertNull("沒有編碼資料", FramePacket.parse(java.util.Arrays.copyOf(wire(), FramePacket.HEADER_BYTES)));
    for (int offset : new int[]{0, 12, 16, 20, 24}) {
      byte[] bad = wire();
      ByteBuffer.wrap(bad).putInt(offset, -1);
      assertNull("負值或過大的欄位，位移 " + offset, FramePacket.parse(bad));
    }
  }
}
