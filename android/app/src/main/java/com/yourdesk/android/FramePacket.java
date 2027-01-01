package com.yourdesk.android;

import java.nio.ByteBuffer;

/** 核心 ReadFrame 交來的一筆影格：固定標頭之後直接是編碼資料，不經 JSON／Base64，也不另外複製。 */
final class FramePacket {
  static final int HEADER_BYTES = 30;
  final long sequence;
  final int display, width, height, x, y, codec;
  final boolean keyframe;
  /** 編碼資料從 HEADER_BYTES 開始，直到陣列結尾。 */
  final byte[] data;

  private FramePacket(byte[] data) {
    ByteBuffer header = ByteBuffer.wrap(data);
    sequence = header.getLong();
    display = header.getInt();
    width = header.getInt(); height = header.getInt();
    x = header.getInt(); y = header.getInt();
    codec = header.get();
    keyframe = header.get() != 0;
    this.data = data;
  }

  int size() { return data.length - HEADER_BYTES; }

  /** 尺寸以有號整數讀取，超出範圍的值會變成負數而被拒絕。 */
  static FramePacket parse(byte[] data) {
    if (data == null || data.length <= HEADER_BYTES
        || data.length - HEADER_BYTES > FramePolicy.MAX_ENCODED_BYTES) return null;
    FramePacket packet = new FramePacket(data);
    return packet.sequence > 0 && packet.x >= 0 && packet.y >= 0
        && FramePolicy.dimensions(packet.width, packet.height) ? packet : null;
  }
}
