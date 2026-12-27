package com.yourdesk.android;

import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import org.junit.Test;

public class DisplayGateTest {
  private final DisplayGate gate = new DisplayGate();

  @Test public void requestsPictureSkippedBeforeConfirmation() {
    assertTrue(gate.accept(0, true, false, 0));
    assertFalse("等待確認時不顯示新螢幕", gate.accept(1, true, true, 0));
    assertFalse("確認前不要求", gate.missed(true, true, 0));
    assertTrue("確認後要求補送", gate.missed(true, false, 1));
    assertFalse("只要求一次", gate.missed(true, false, 1));
  }

  @Test public void requestsPictureSkippedBeforeRemoteChange() {
    assertTrue(gate.accept(0, true, false, 0));
    assertFalse("對方自行切換，通知尚未抵達", gate.accept(1, true, false, 0));
    assertTrue(gate.missed(true, false, 1));
  }

  @Test public void ignoresFramesOfThePreviousDisplay() {
    assertFalse("切換前的舊影格", gate.accept(0, true, true, 0));
    assertFalse(gate.missed(true, false, 1));
    assertTrue(gate.accept(1, true, false, 1));
    assertFalse("稍後切換回來時不多要求", gate.missed(true, false, 0));
  }

  @Test public void showsFramesBeforeDisplaysAreKnown() {
    assertTrue(gate.accept(2, false, false, -1));
    assertFalse("沒有螢幕時不顯示", gate.accept(0, true, false, -1));
    gate.reset();
    assertFalse(gate.missed(true, false, 0));
  }
}
