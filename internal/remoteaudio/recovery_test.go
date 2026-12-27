package remoteaudio

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

var errDeviceLost = errors.New("device lost")

// recoveryRig 提供可在途中失效的擷取與播放裝置；欄位只在 synctest.Wait 之後由測試讀寫。
type recoveryRig struct {
	mode    int  // 要觀察的裝置：3 為擷取、4 為播放。
	refuse  bool // 無法開啟。
	useless bool // 可以開啟，但無法使用。
	current *recoveryDevice
	number  uint64 // receiveContinuously 最近送出的序號。
	opens   atomic.Int32
	calls   atomic.Int32 // 成功處理的次數。
}

type recoveryDevice struct {
	rig  *recoveryRig
	dead bool
}

func (d *recoveryDevice) hardware() bool { return false }
func (d *recoveryDevice) close()         {}
func (d *recoveryDevice) process([]byte) ([]byte, error) {
	if d.dead {
		return nil, errDeviceLost
	}
	d.rig.calls.Add(1)
	return captureTestData(OpusFrameSamples*2*Channels, 1), nil
}

func (r *recoveryRig) open(mode, _, _, _ int) (device, error) {
	if mode != r.mode {
		return &captureTestDevice{processFunc: func([]byte) ([]byte, error) { return []byte{1, 2, 3, 4}, nil }}, nil
	}
	r.opens.Add(1)
	if r.refuse {
		return nil, errDeviceLost
	}
	r.current = &recoveryDevice{rig: r, dead: r.useless}
	return r.current, nil
}

func TestSourceReopensLostCapture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rig := &recoveryRig{mode: 3}
		source := &Source{open: rig.open}
		settings := Settings{Enabled: true, Codec: "opus", Generation: 1}.Normalized()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		var sent uint64
		go func() {
			defer close(done)
			source.Run(ctx, func(wire []byte) error {
				packet, err := Parse(wire)
				if err != nil || packet.Generation == 1 && packet.Sequence != sent+1 {
					t.Errorf("packet %d after %d: %v", packet.Sequence, sent, err)
				}
				sent = packet.Sequence
				return nil
			})
		}()
		defer func() { cancel(); <-done }()
		// renew 每秒更新租約，與檢視端相同；回傳期間是否曾回報錯誤。
		renew := func(seconds int) (failed bool) {
			for range seconds {
				status, err := source.Configure(settings)
				if err != nil {
					t.Fatal(err)
				}
				failed = failed || status.Error != ""
				time.Sleep(time.Second)
				synctest.Wait()
			}
			return failed
		}
		if renew(15) || sent == 0 {
			t.Fatal("capture did not start")
		}
		// 裝置更換：立即重新開啟，檢視端不會看到錯誤。
		rig.current.dead = true
		before := sent
		if renew(15) || sent == before || rig.opens.Load() != 2 {
			t.Fatalf("not reopened: %d opens, %d packets", rig.opens.Load(), sent-before)
		}
		// 一段時間沒有任何裝置：回報錯誤，逐漸放慢重試，裝置回來後恢復。
		rig.current.dead, rig.refuse = true, true
		before = sent
		if !renew(60) || sent != before {
			t.Fatal("a missing device was not reported")
		}
		if attempts := rig.opens.Load() - 2; attempts < 4 || attempts > 8 {
			t.Fatalf("%d attempts within a minute", attempts)
		}
		rig.refuse = false
		renew(35)
		if status, _ := source.Configure(settings); sent == before || !status.Enabled || status.Error != "" {
			t.Fatalf("did not recover: %+v", status)
		}
		// 能開啟但一直無法使用時，同樣放慢重試。
		renew(15)
		opens := rig.opens.Load()
		rig.current.dead, rig.useless = true, true
		renew(60)
		if attempts := rig.opens.Load() - opens; attempts < 4 || attempts > 8 {
			t.Fatalf("%d attempts with a useless device", attempts)
		}
		// 一開始就無法開啟（例如沒有權限）時不重試。
		rig.refuse, opens = true, rig.opens.Load()
		settings.Generation++
		if !renew(60) || rig.opens.Load() != opens+1 {
			t.Fatalf("%d attempts without permission", rig.opens.Load()-opens)
		}
	})
}

// receiveContinuously 每 20 ms 送入一包，steps 依序於各階段開始時執行；回傳錯誤回報次數。
func receiveContinuously(t *testing.T, rig *recoveryRig, steps ...func() time.Duration) (reports int) {
	synctest.Test(t, func(t *testing.T) {
		settings := Settings{Enabled: true, Codec: "opus", Generation: 1}.Normalized()
		inbox := make(chan []byte)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			runReceiver(ctx, rig.open, inbox, func() Settings { return settings }, func(string) { reports++ })
		}()
		for _, step := range steps {
			synctest.Wait()
			for until := time.Now().Add(step()); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
				rig.number++
				inbox <- Packet{1, rig.number, settings.WireCodec(), []byte{1}}.Marshal()
				synctest.Wait()
			}
		}
		cancel()
		<-done
	})
	return reports
}

func TestReceiverReopensLostPlayer(t *testing.T) {
	stable := func() time.Duration { return playbackRecover + time.Second }
	t.Run("device replaced", func(t *testing.T) {
		rig, before := &recoveryRig{mode: 4}, int32(0)
		reports := receiveContinuously(t, rig, stable, func() time.Duration {
			rig.current.dead, before = true, rig.calls.Load()
			return time.Second
		})
		// 失效的一包與重新累積的期間沒有聲音，其餘都要播放。
		if played := rig.calls.Load() - before; reports != 0 || rig.opens.Load() != 2 || played < 45 {
			t.Fatalf("%d reports, %d opens, %d packets played", reports, rig.opens.Load(), played)
		}
	})
	t.Run("device returns", func(t *testing.T) {
		rig, before := &recoveryRig{mode: 4}, int32(0)
		reports := receiveContinuously(t, rig, stable, func() time.Duration {
			rig.current.dead, rig.refuse, before = true, true, rig.calls.Load()
			return 2 * time.Second
		}, func() time.Duration {
			if attempts := rig.opens.Load() - 1; attempts > 8 {
				t.Errorf("%d attempts within two seconds", attempts)
			}
			rig.refuse = false
			return time.Second
		})
		if played := rig.calls.Load() - before; reports != 0 || played < 25 {
			t.Fatalf("%d reports, %d packets played", reports, played)
		}
	})
	// 例如拔除同時提供網路與聲音的擴充座：被控端的租約到期，恢復後從頭編號。
	t.Run("device and network lost together", func(t *testing.T) {
		rig, before := &recoveryRig{mode: 4}, int32(0)
		reports := receiveContinuously(t, rig, stable, func() time.Duration {
			rig.current.dead = true
			return 20 * time.Millisecond
		}, func() time.Duration {
			const outage = 12 * time.Second
			time.Sleep(outage)
			rig.number, before = 0, rig.calls.Load()
			return outage + time.Second // 期限自呼叫前起算。
		})
		if played := rig.calls.Load() - before; reports != 0 || played < 45 {
			t.Fatalf("%d reports, %d packets played", reports, played)
		}
	})
	for _, useless := range []bool{false, true} {
		rig := &recoveryRig{mode: 4}
		reports := receiveContinuously(t, rig, stable, func() time.Duration {
			rig.current.dead, rig.refuse, rig.useless = true, !useless, useless
			return 2 * playbackRecover
		})
		if reports != 1 || rig.opens.Load() > 25 {
			t.Fatalf("useless=%v: %d reports, %d opens", useless, reports, rig.opens.Load())
		}
		// 一開始就無法播放時立即回報，不重試。
		rig = &recoveryRig{mode: 4, refuse: !useless, useless: useless}
		if reports = receiveContinuously(t, rig, stable); reports != 1 || rig.opens.Load() != 1 {
			t.Fatalf("useless=%v: %d reports, %d opens at start", useless, reports, rig.opens.Load())
		}
	}
}

// 不足三包的提示音也要播放，不可留到下一個聲音才一起播出。
func TestReceiverPlaysShortSound(t *testing.T) {
	rig := &recoveryRig{mode: 4}
	receiveContinuously(t, rig, func() time.Duration { return 40 * time.Millisecond }, func() time.Duration {
		if rig.opens.Load() != 0 {
			t.Error("played before the lead was filled")
		}
		time.Sleep(3 * playbackSettle / 2)
		synctest.Wait()
		if rig.calls.Load() != 2 {
			t.Errorf("%d of 2 packets played", rig.calls.Load())
		}
		return 0
	})
}
