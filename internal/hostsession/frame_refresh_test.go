package hostsession

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"testing/synctest"
	"time"
	"yourdesk/internal/desktop"
)

// 分別涵蓋持續擷取無新幀，以及相容擷取每輪都交付相同像素的情況。
func TestStaticStreamRefresh(t *testing.T) {
	for _, fps := range []int{3, 5, 12, 20, 60} {
		for _, continuous := range []bool{false, true} {
			t.Run(fmt.Sprintf("%dfps/continuous=%t", fps, continuous), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var r idleFrameRefresh
					source := image.NewRGBA(image.Rect(0, 0, 64, 49))
					enc := desktop.DeltaEncoder{TileSize: 16, Quality: 85, CompareBytes: 1 << 20}
					snapshots, sent, videos := 0, 0, 0
					capture := func() (image.Image, error) {
						if continuous {
							return source, nil
						}
						return nil, desktop.ErrNoNewFrame
					}
					snapshot := func() (image.Image, error) { snapshots++; return source, nil }
					for tick := 0; tick < fps*3; tick++ {
						if tick > 0 {
							time.Sleep(time.Second / time.Duration(fps))
						}
						img, refresh, err := r.capture(false, capture, snapshot)
						if errors.Is(err, desktop.ErrNoNewFrame) {
							continue
						}
						if err != nil || img != source {
							t.Fatalf("取樣失敗 %v", err)
						}
						videos++
						patches, err := enc.EncodeWithRefresh(img, false, refresh)
						if err != nil {
							t.Fatal(err)
						}
						if len(patches) == 0 {
							continue
						}
						patch := patches[0]
						decoded, err := jpeg.Decode(bytes.NewReader(patch.JPEG))
						if err != nil || decoded.Bounds().Size() != image.Pt(patch.Width, patch.Height) {
							t.Fatalf("無法解碼 %v", err)
						}
						if sent == 0 {
							if !patch.Keyframe {
								t.Fatal("缺少初始完整影格")
							}
						} else if at := image.Pt(patch.X, patch.Y); sent <= 4 && (at != image.Pt(0, (sent-1)*16) || patch.Width != 64) ||
							sent > 4 && (at != image.Pt((sent-5)%4*16, (sent-5)/4*16) || patch.Width != 16) || patch.Keyframe || patch.Y+patch.Height > 49 {
							t.Fatalf("第 %d 次未先逐排、再逐格補送：%v %d×%d", sent, at, patch.Width, patch.Height)
						}
						sent++
					}
					if sent != 9 || videos < 9 || continuous && snapshots != 0 || !continuous && snapshots != 9 {
						t.Fatalf("三秒內 JPEG 更新 %d 次，影片取樣 %d 次，額外截圖 %d 次", sent, videos, snapshots)
					}
					if want := uint64(fps * 3); continuous && r.content != want || !continuous && r.content != 0 {
						t.Fatalf("回報 %d 次新畫面", r.content)
					}
					// 更新期限剛好遇到變動，必須優先傳送實際變動區域。
					source.Set(40, 34, color.White)
					patches, err := enc.EncodeWithRefresh(source, false, true)
					if err != nil || len(patches) != 1 || patches[0].X != 32 || patches[0].Y != 32 {
						t.Fatalf("漏送變動 %v", err)
					}
					patches, err = enc.EncodeWithRefresh(source, true, true)
					if err != nil || len(patches) != 1 || !patches[0].Keyframe {
						t.Fatal("完整恢復要求被略過")
					}
				})
			})
		}
	}
}

func TestRefreshRecoveryAndErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var r idleFrameRefresh
		snapshots := 0
		noChange := func() (image.Image, error) { return nil, desktop.ErrNoNewFrame }
		snapshot := func() (image.Image, error) { snapshots++; return image.NewRGBA(image.Rect(0, 0, 2, 2)), nil }
		for _, requested := range []bool{false, true} {
			if _, refresh, err := r.capture(requested, noChange, snapshot); err != nil || !refresh {
				t.Fatal("首次或主動恢復沒有立即取樣")
			}
		}
		time.Sleep(time.Hour)
		if _, _, err := r.capture(false, noChange, snapshot); err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.capture(false, noChange, snapshot); !errors.Is(err, desktop.ErrNoNewFrame) || snapshots != 3 {
			t.Fatal("恢復後突發補送舊幀")
		}
		failure := errors.New("擷取中斷")
		fail := func() (image.Image, error) { return nil, failure }
		if _, _, err := r.capture(true, fail, snapshot); !errors.Is(err, failure) || snapshots != 3 {
			t.Fatal("忽略原生擷取失敗")
		}
		if _, _, err := r.capture(true, noChange, fail); !errors.Is(err, failure) {
			t.Fatal("忽略補擷取失敗")
		}
	})
}
