package remoteaudio

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// clockedPlayer 模擬以自己的時脈播放的裝置，記錄中斷、捨棄與延遲。
type clockedPlayer struct {
	rate    float64 // 相對於來源的播放速度。
	free    time.Time
	ends    []time.Time
	gaps    int
	silent  time.Duration
	dropped int
	depth   time.Duration // 各包排入前剩餘量的總和。
	count   int
}

func (p *clockedPlayer) hardware() bool { return false }
func (p *clockedPlayer) close()         {}
func (p *clockedPlayer) queued() (time.Duration, bool) {
	return max(0, time.Until(p.free)), true
}
func (p *clockedPlayer) process(pcm []byte) ([]byte, error) {
	now := time.Now()
	for len(p.ends) > 0 && !p.ends[0].After(now) {
		p.ends = p.ends[1:]
	}
	if len(p.ends) == 8 { // 與 macOS 的緩衝數相同。
		p.dropped++
		return nil, nil
	}
	if p.free.IsZero() {
		p.free = now
	}
	if gap := now.Sub(p.free); gap > 0 {
		p.gaps++
		p.silent += gap
		p.free = now
	}
	p.count++
	p.depth += p.free.Sub(now)
	p.free = p.free.Add(time.Duration(float64(len(pcm)/(2*Channels)) / SampleRate / p.rate * float64(time.Second)))
	p.ends = append(p.ends, p.free)
	return nil, nil
}
func (p *clockedPlayer) average() time.Duration { return p.depth / time.Duration(p.count) }

type pcmDecoder struct{}

func (pcmDecoder) hardware() bool { return false }
func (pcmDecoder) close()         {}
func (pcmDecoder) process([]byte) ([]byte, error) {
	return make([]byte, OpusFrameSamples*2*Channels), nil
}
func (pcmDecoder) conceal() ([]byte, error) { return pcmDecoder{}.process(nil) }

// playFor 每 20 ms 傳送一包，delay 為各包的網路延遲；以虛擬時間執行。
func playFor(t *testing.T, ppm float64, length time.Duration, delay func(at time.Duration) time.Duration) *clockedPlayer {
	player := &clockedPlayer{rate: 1 + ppm/1e6}
	synctest.Test(t, func(t *testing.T) {
		settings := Settings{Enabled: true, Codec: "opus", Generation: 1}.Normalized()
		inbox := make(chan []byte, 8)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			runReceiver(ctx, func(mode, _, _, _ int) (device, error) {
				if mode == 4 {
					return player, nil
				}
				return pcmDecoder{}, nil
			}, inbox, func() Settings { return settings }, func(message string) { t.Error(message) })
		}()
		start := time.Now()
		for i := range int(length / (20 * time.Millisecond)) {
			at := time.Duration(i) * 20 * time.Millisecond
			time.Sleep(time.Until(start.Add(at + delay(at))))
			inbox <- Packet{1, uint64(i + 1), settings.WireCodec(), make([]byte, 100)}.Marshal()
		}
		cancel()
		<-done
	})
	return player
}

func TestPlaybackFollowsSourceClock(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	jitter := func(time.Duration) time.Duration {
		return time.Duration(random.ExpFloat64() * float64(500*time.Microsecond))
	}
	// 實際的時脈差約在 100 ppm 以內；放大以縮短測試。不調整時，分別約 10 分鐘與 2 分鐘後開始捨棄或中斷。
	for ppm, length := range map[float64]time.Duration{-200: 15 * time.Minute, 300: 4 * time.Minute} {
		player := playFor(t, ppm, length, jitter)
		if player.gaps != 0 || player.dropped != 0 {
			t.Errorf("%+.0f ppm: %d gaps (%v), %d packets dropped", ppm, player.gaps, player.silent, player.dropped)
		}
		if average := player.average(); average < 15*time.Millisecond || average > 110*time.Millisecond {
			t.Errorf("%+.0f ppm: average delay %v", ppm, average)
		}
	}
}

// 網路延遲永久增加時只在當下中斷一次，之後恢復原本的餘裕。
func TestPlaybackRefillsAfterRunningDry(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	player := playFor(t, 0, 3*time.Minute, func(at time.Duration) time.Duration {
		delay := time.Duration(random.ExpFloat64() * float64(500*time.Microsecond))
		if at > time.Minute {
			delay += 100 * time.Millisecond
		}
		return delay
	})
	if player.gaps != 1 || player.silent > 110*time.Millisecond || player.dropped != 0 {
		t.Fatalf("%d gaps (%v), %d packets dropped", player.gaps, player.silent, player.dropped)
	}
	if average := player.average(); average < 30*time.Millisecond || average > 60*time.Millisecond {
		t.Fatalf("average delay %v", average)
	}
}

// 偶爾停頓的網路需要較大的緩衝；不可因平時用不到就縮短而反覆中斷。
func TestPlaybackKeepsReserveForNetworkStalls(t *testing.T) {
	player := playFor(t, 0, 13*time.Minute, func(at time.Duration) time.Duration {
		if since := at % (4 * time.Minute); at > time.Minute && since < 100*time.Millisecond {
			return 100*time.Millisecond - since // 每四分鐘停頓 100 ms，之後一次到達。
		}
		return 0
	})
	if player.gaps != 1 || player.silent > 70*time.Millisecond {
		t.Fatalf("%d gaps (%v)", player.gaps, player.silent)
	}
}

func TestPacerShortensLongDelay(t *testing.T) {
	var pace pacer
	now := time.Now()
	depth, changed := 150*time.Millisecond, 0
	pcm := make([]byte, OpusFrameSamples*2*Channels)
	for elapsed := time.Duration(0); elapsed < 20*time.Minute; elapsed += 20 * time.Millisecond {
		pace.observe(depth, now.Add(elapsed))
		size := len(pace.apply(pcm))
		if size != len(pcm) && elapsed < 5*time.Minute-paceWindow {
			t.Fatalf("shortened after only %v", elapsed)
		}
		if size > len(pcm) || size < len(pcm)-paceStep*2*Channels {
			t.Fatalf("packet became %d bytes", size)
		}
		changed += (len(pcm) - size) / (2 * Channels)
		depth -= time.Duration(len(pcm)-size) / (2 * Channels) * time.Second / SampleRate
	}
	if depth > paceHigh || depth < paceGoal || changed == 0 {
		t.Fatalf("delay settled at %v after removing %d samples", depth, changed)
	}
}

func TestPacerJudgesReserve(t *testing.T) {
	// 模擬 windows 個觀察期間；lowest 為每個期間中一包的剩餘量，其餘為 usual。
	watch := func(pace *pacer, start time.Time, windows int, usual, lowest time.Duration) time.Time {
		for range windows {
			for i := range 251 {
				depth := usual
				if i == 100 {
					depth = lowest
				}
				pace.observe(depth, start.Add(time.Duration(i)*20*time.Millisecond))
			}
			start = start.Add(251 * 20 * time.Millisecond)
		}
		return start
	}
	var pace pacer
	watch(&pace, time.Now(), 1, 45*time.Millisecond, 5*time.Millisecond)
	if pace.pending <= 0 {
		t.Error("a nearly empty buffer was not refilled")
	}
	// 平時已有足夠緩衝，只是網路停頓使其短暫見底；增加只會延後聲音。
	pace = pacer{}
	watch(&pace, time.Now(), 1, 120*time.Millisecond, 5*time.Millisecond)
	if pace.pending != 0 {
		t.Errorf("a network stall changed the delay by %d samples", pace.pending)
	}
	// 曾經用盡就表示需要目前的緩衝，五分鐘內不得縮短。
	pace = pacer{}
	at := watch(&pace, time.Now(), paceMemory-1, 120*time.Millisecond, 120*time.Millisecond)
	pace.drained()
	at = watch(&pace, at, paceMemory-1, 120*time.Millisecond, 120*time.Millisecond)
	if pace.pending != 0 {
		t.Error("the delay was shortened soon after running dry")
	}
	watch(&pace, at, 1, 120*time.Millisecond, 120*time.Millisecond)
	if pace.pending >= 0 {
		t.Error("a delay that stayed long was not shortened")
	}
}

// 伸縮後各包仍須相接，且內容與連續的原音一致。
func TestPacerKeepsSoundContinuous(t *testing.T) {
	const frequency, amplitude = 1000.0, 12000.0
	tone := func(position float64, channel int) float64 {
		return amplitude * math.Sin(2*math.Pi*frequency*position/SampleRate+float64(channel))
	}
	for _, direction := range []int{-1, 1} {
		var pace pacer
		position := 0 // 已輸入的取樣框數。
		for packet := range 400 {
			frames := OpusFrameSamples
			if packet%3 == 0 {
				frames = FrameBytes / (2 * Channels) // AAC 的包長。
			}
			pcm := make([]byte, frames*2*Channels)
			for i := range frames {
				for channel := range Channels {
					binary.LittleEndian.PutUint16(pcm[(i*Channels+channel)*2:], uint16(int16(math.Round(tone(float64(position+i), channel)))))
				}
			}
			original := bytes.Clone(pcm)
			if packet%2 == 1 {
				pace.pending = direction * paceStep
			}
			out := pace.apply(pcm)
			if !bytes.Equal(pcm, original) {
				t.Fatal("input was modified")
			}
			size := len(out) / (2 * Channels)
			if want := frames + packet%2*direction*paceStep; size != want || pace.pending != 0 {
				t.Fatalf("packet has %d frames, want %d (%d pending)", size, want, pace.pending)
			}
			if packet%2 == 0 && &out[0] != &pcm[0] {
				t.Fatal("unchanged packet was copied")
			}
			// 每包涵蓋原音中相同的一段；逐一比對，包括與前一包的交界。
			for i := range size {
				source := float64(position) + float64(i)*float64(frames)/float64(size)
				for channel := range Channels {
					got := float64(int16(binary.LittleEndian.Uint16(out[(i*Channels+channel)*2:])))
					if want := tone(source, channel); math.Abs(got-want) > 8 {
						t.Fatalf("packet %d frame %d: %v, want %v", packet, i, got, want)
					}
				}
			}
			position += frames
		}
	}
	// 滿刻度的內容不得溢位。
	pace := pacer{pending: paceStep}
	loud := make([]byte, OpusFrameSamples*2*Channels)
	for i := range len(loud) / 2 {
		value := int16(math.MaxInt16)
		if i/Channels/8%2 == 0 {
			value = math.MinInt16
		}
		binary.LittleEndian.PutUint16(loud[i*2:], uint16(value))
	}
	out := pace.apply(loud)
	for i := range len(out) / 2 {
		// 位於兩個同號取樣之間時，溢位會使正負號反轉。
		frame := float64(i/Channels) * OpusFrameSamples / float64(OpusFrameSamples+paceStep)
		if math.Mod(frame, 8) < 7 {
			value := int16(binary.LittleEndian.Uint16(out[i*2:]))
			if negative := int(frame)/8%2 == 0; negative != (value < 0) {
				t.Fatalf("sample %d overflowed: %d", i, value)
			}
		}
	}
	if short := []byte{1, 2, 3, 4}; !bytes.Equal((&pacer{pending: 2}).apply(short), short) {
		t.Fatal("short packet changed")
	}
}

// 以全零資料檢查原生播放裝置；不會發出聲音，但需要音效輸出裝置。
func TestNativePlaybackResumesAfterRunningDry(t *testing.T) {
	if os.Getenv("YOURDESK_AUDIO_SMOKE") != "1" {
		t.Skip("需明確啟用裝置 Smoke")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	player, err := openNative(4, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer player.close()
	silence := make([]byte, OpusFrameSamples*2*Channels)
	play := func(packets int) {
		for range packets {
			if _, err := player.process(silence); err != nil {
				t.Fatal(err)
			}
		}
	}
	drain := func() time.Duration {
		start := time.Now()
		for time.Since(start) < 2*time.Second {
			if depth, known := player.(queuer).queued(); known && depth == 0 {
				return time.Since(start)
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("playback did not finish")
		return 0
	}
	play(3)
	drain()
	var took []time.Duration
	for range 5 {
		time.Sleep(200 * time.Millisecond)
		play(5)
		took = append(took, drain())
	}
	// 修正前，用盡 200 ms 後排入的 100 ms 會立即被略過。
	slices.Sort(took)
	if took[2] < 80*time.Millisecond || took[2] > 200*time.Millisecond {
		t.Fatalf("100 ms of audio played in %v", took)
	}
}
