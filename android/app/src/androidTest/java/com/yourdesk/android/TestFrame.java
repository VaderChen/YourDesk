package com.yourdesk.android;

import java.nio.ByteBuffer;

/** 依核心 ReadFrame 的格式建立影格，供不經網路的裝置測試直接交給 MainActivity。 */
final class TestFrame {
  private TestFrame() {}

  static byte[] packet(long sequence, int display, int codec, int width, int height, boolean keyframe, byte[] data) {
    return ByteBuffer.allocate(FramePacket.HEADER_BYTES + data.length)
        .putLong(sequence).putInt(display).putInt(width).putInt(height).putInt(0).putInt(0)
        .put((byte) codec).put((byte) (keyframe ? 1 : 0)).put(data).array();
  }
}
