package remoteaudio

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"
)

type receiverLog struct {
	mu     sync.Mutex
	events []string
}

func (l *receiverLog) add(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, fmt.Sprintf(format, args...))
}

func (l *receiverLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events)
}

type logDecoder struct{ log *receiverLog }

func (d logDecoder) hardware() bool                   { return false }
func (d logDecoder) close()                           { d.log.add("decoder closed") }
func (d logDecoder) process(b []byte) ([]byte, error) { return b[:1], nil }

type concealingDecoder struct{ logDecoder }

func (d concealingDecoder) conceal() ([]byte, error) { return []byte{0}, nil }

type logPlayer struct{ log *receiverLog }

func (d logPlayer) hardware() bool { return false }
func (d logPlayer) close()         { d.log.add("player closed") }
func (d logPlayer) process(b []byte) ([]byte, error) {
	d.log.add("play %d", b[0])
	return nil, nil
}

// receiveAudio 依序送入各包並回傳裝置動作；播放內容為序號，0 表示補償。
func receiveAudio(t *testing.T, codec string, sequences ...uint64) []string {
	t.Helper()
	settings := Settings{Enabled: true, Codec: codec, Profile: "standard", Generation: 1}.Normalized()
	log := &receiverLog{}
	open := func(mode, _, _, _ int) (device, error) {
		if mode == 4 {
			log.add("player opened")
			return logPlayer{log}, nil
		}
		log.add("decoder opened")
		if codec == "opus" {
			return concealingDecoder{logDecoder{log}}, nil
		}
		return logDecoder{log}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	inbox := make(chan []byte)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runReceiver(ctx, open, inbox, func() Settings { return settings }, func(message string) { t.Error(message) })
	}()
	for _, sequence := range sequences {
		data := make([]byte, 8)
		data[0] = byte(sequence)
		select {
		case inbox <- Packet{1, sequence, settings.WireCodec(), data}.Marshal():
		case <-time.After(5 * time.Second):
			t.Fatal("receiver stalled")
		}
	}
	// 無緩衝通道：再收下一則無效訊息，表示先前的包已處理完畢。
	inbox <- []byte("invalid")
	events := log.snapshot()
	cancel()
	<-done
	return events
}

func TestReceiverConcealsLossWithoutReopeningPlayer(t *testing.T) {
	// 遺失 5；7 先到、6 遲到。
	got := receiveAudio(t, "opus", 1, 2, 3, 4, 6, 5, 8, 7, 9)
	want := []string{"decoder opened", "player opened", "play 1", "play 2", "play 3", "play 4", "play 0", "play 6", "play 0", "play 8", "play 9"}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestReceiverRebuildsOnlyDecoderAfterLongGap(t *testing.T) {
	want := []string{"decoder opened", "player opened", "play 1", "play 2", "play 3", "decoder closed", "decoder opened", "play 20"}
	if got := receiveAudio(t, "opus", 1, 2, 3, 20); !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
	// AAC 沒有補償；任何缺口都只重建解碼器。
	want[len(want)-1] = "play 5"
	if got := receiveAudio(t, "aac", 1, 2, 3, 5); !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

func TestReceiverBuffersBeforeOpeningPlayer(t *testing.T) {
	if got := receiveAudio(t, "opus", 1, 2); !slices.Equal(got, []string{"decoder opened"}) {
		t.Fatalf("player started before the lead was filled: %q", got)
	}
	// 累積期間遺失的包也以補償計入。
	if got, want := receiveAudio(t, "opus", 1, 3), []string{"decoder opened", "player opened", "play 1", "play 0", "play 3"}; !slices.Equal(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}
