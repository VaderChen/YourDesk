package com.yourdesk.android;

/**
 * 判斷影格是否屬於目前的螢幕。影格與切換通知分開傳送，新螢幕的影格可能較早抵達而被略過；
 * 桌面靜止時不會再有其他影格，因此通知抵達後須主動要求補送，否則會一直等待畫面。
 */
final class DisplayGate {
  private static final int NONE = Integer.MIN_VALUE;
  private int skipped = NONE;

  /** 影格不屬於目前的螢幕時回傳 false，並記住它的螢幕。 */
  boolean accept(int display, boolean known, boolean pending, int host) {
    boolean accepted = !pending && (!known || (host >= 0 && display == host));
    skipped = accepted ? NONE : display;
    return accepted;
  }

  /** 目前螢幕的影格曾被略過時回傳 true，每次略過只回報一次。 */
  boolean missed(boolean known, boolean pending, int host) {
    if (skipped == NONE || !known || pending || skipped != host) return false;
    skipped = NONE;
    return true;
  }

  void reset() { skipped = NONE; }
}
