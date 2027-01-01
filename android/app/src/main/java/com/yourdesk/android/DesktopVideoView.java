package com.yourdesk.android;

import android.content.Context;
import android.view.Surface;
import android.view.SurfaceHolder;
import android.view.SurfaceView;
import android.widget.FrameLayout;

/**
 * 顯示硬體解碼的影片。解碼器直接輸出到系統合成器，影格不經過 App 的繪圖；若用 TextureView，每張影格都要
 * 喚醒主執行緒並重畫整個視窗，連同網頁層，耗用比解碼本身還多。
 *
 * 本身填滿可用區域並接收觸控；縮放與平移只移動內層的畫面，超出範圍的部分由這裡裁切。畫面以外保持透明，
 * 等比例顯示留下的黑邊由下層決定。
 */
final class DesktopVideoView extends FrameLayout {
  interface Listener {
    void onSurfaceCreated(Surface surface);
    /** 返回後系統就會收回 Surface，必須先停止輸出。 */
    void onSurfaceDestroyed();
    void onSizeChanged();
  }

  private final SurfaceView picture;
  private final Listener listener;

  DesktopVideoView(Context context, Listener listener) {
    super(context);
    this.listener = listener;
    picture = new SurfaceView(context);
    picture.setPivotX(0);
    picture.setPivotY(0);
    picture.getHolder().addCallback(new SurfaceHolder.Callback() {
      @Override public void surfaceCreated(SurfaceHolder holder) { listener.onSurfaceCreated(holder.getSurface()); }
      @Override public void surfaceChanged(SurfaceHolder holder, int format, int width, int height) { }
      @Override public void surfaceDestroyed(SurfaceHolder holder) { listener.onSurfaceDestroyed(); }
    });
    addView(picture, new LayoutParams(-1, -1));
  }

  @Override protected void onSizeChanged(int width, int height, int oldWidth, int oldHeight) {
    super.onSizeChanged(width, height, oldWidth, oldHeight);
    listener.onSizeChanged();
  }

  /** 把畫面放到 area；沒有改變時不會重畫。 */
  void place(DesktopViewport.Geometry area) {
    picture.setScaleX(area.width / area.viewWidth);
    picture.setScaleY(area.height / area.viewHeight);
    picture.setTranslationX(area.left);
    picture.setTranslationY(area.top);
  }
}
