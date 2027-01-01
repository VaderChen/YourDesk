package core

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"sync"
	"testing"
	"time"
	"yourdeskandroid/core/internal/p2p"
)

func TestFrameRingWrapGrowthAndRelease(t *testing.T) {
	v := NewViewer()
	next, received := uint64(1), uint64(1)
	for round := 0; round < 100; round++ {
		// Varying bursts force wraparound, then growth while the head is nonzero.
		for n := 0; n < 1+round%31; n++ {
			v.enqueueFrame(p2p.Frame{Sequence: next, Keyframe: next == 1, JPEG: []byte{byte(next)}})
			next++
		}
		for n := 0; n < 1+round%29 && received < next; n++ {
			f := v.popFrame()
			if f == nil || f.Sequence != received || f.JPEG[0] != byte(received) {
				t.Fatalf("lost/reordered frame %d: %v", received, f)
			}
			received++
		}
		if len(v.frames) > maxQueuedFrames || v.frameCount != int(next-received) || v.frameBytes != int(next-received) {
			t.Fatal("ring storage or accounting exceeded the logical queue")
		}
	}
	for received < next {
		if f := v.popFrame(); f == nil || f.Sequence != received {
			t.Fatalf("drain reordered frame %d", received)
		}
		received++
	}
	for _, f := range v.frames {
		if f != nil {
			t.Fatal("empty ring retained a consumed payload")
		}
	}
	v.Close()
	if v.frames != nil || v.frameCount != 0 || v.frameHead != 0 {
		t.Fatal("close retained the ring storage")
	}
}

func BenchmarkFrameQueue(b *testing.B) {
	for _, size := range []int{1, 64, 512} {
		b.Run(fmt.Sprintf("Burst%d", size), func(b *testing.B) {
			v := NewViewer()
			f := p2p.Frame{Keyframe: true, JPEG: []byte{1}}
			b.ReportAllocs()
			for b.Loop() {
				for n := 0; n < size; n++ {
					v.enqueueFrame(f)
				}
				for n := 0; n < size; n++ {
					if v.popFrame() == nil {
						b.Fatal("missing frame")
					}
				}
			}
		})
	}
}

type frameReader struct {
	refuse bool
	states int
	got    []uint64
	last   []byte
}

func (l *frameReader) StateChanged() { l.states++ }
func (l *frameReader) FrameReady(data []byte) bool {
	if l.refuse {
		return false
	}
	l.got, l.last = append(l.got, binary.BigEndian.Uint64(data)), bytes.Clone(data)
	return true
}

// 讀取端在畫面靜止時不輪詢，因此每一種需要處理的情況都必須通知。
func TestFrameListenerIsNotified(t *testing.T) {
	v := NewViewer()
	l := &frameReader{}
	v.SetFrameListener(l)
	v.enqueueFrame(p2p.Frame{Sequence: 1, Keyframe: true, JPEG: []byte{1}})
	if len(l.got) != 1 || l.states != 0 {
		t.Fatalf("new frame: %+v", l)
	}
	v.enqueueSessionFrame(p2p.Frame{Sequence: 2, Keyframe: true, JPEG: []byte{1}}, 9)
	if len(l.got) != 1 || l.states != 0 {
		t.Fatal("a frame from another connection was reported")
	}
	v.enqueueFrame(p2p.Frame{Sequence: 2})
	if l.states != 1 || !v.ConsumeFrameRecoveryRequest() {
		t.Fatalf("recovery request: %+v", l)
	}
	v.enqueueFrame(p2p.Frame{Sequence: 3, JPEG: []byte{1}})
	if l.states != 2 || len(l.got) != 1 {
		t.Fatalf("a frame that depends on a lost one was delivered: %+v", l)
	}
	v.Close()
	if v.listener != nil {
		t.Fatal("close kept the listener, which holds the Android activity")
	}
}

// 讀取端收不下時影格留在佇列；佇列讀完之前不可直接交付較新的影格。
func TestRefusedFramesKeepOrder(t *testing.T) {
	v := NewViewer()
	l := &frameReader{}
	v.SetFrameListener(l)
	send := func(sequence uint64) {
		v.enqueueFrame(p2p.Frame{Sequence: sequence, Keyframe: sequence == 1, JPEG: []byte{byte(sequence)}})
	}
	send(1)
	l.refuse = true
	send(2)
	l.refuse = false
	send(3)
	if len(l.got) != 1 || l.states != 2 {
		t.Fatalf("a newer frame overtook the queue: %+v", l)
	}
	for want := uint64(2); want <= 3; want++ {
		if data := v.ReadFrame(); data == nil || binary.BigEndian.Uint64(data) != want {
			t.Fatalf("queued frame %d: %v", want, data)
		}
	}
	send(4)
	if len(l.got) != 2 || l.got[1] != 4 || v.ReadFrame() != nil {
		t.Fatalf("direct delivery did not resume: %+v", l)
	}
}

// 直接交付與 ReadFrame 使用相同格式，重用的暫存區不可殘留前一張較長影格的內容。
func TestDeliveredFrameMatchesReadFrame(t *testing.T) {
	direct, queued := NewViewer(), NewViewer()
	l := &frameReader{}
	direct.SetFrameListener(l)
	for n, size := range []int{5000, 7, maxDeliveryBuffer + 1, 9} {
		f := p2p.Frame{Sequence: uint64(n + 1), Display: 2, Width: 1920, Height: 1080, X: 3, Y: 4, Codec: 2,
			Keyframe: n == 0, JPEG: bytes.Repeat([]byte{byte(n + 1)}, size)}
		direct.enqueueFrame(f)
		queued.enqueueFrame(f)
		if want := queued.ReadFrame(); !bytes.Equal(l.last, want) || len(want) != frameHeaderBytes+size {
			t.Fatalf("frame %d differs: %d, %d bytes", n, len(l.last), len(want))
		}
		if cap(direct.delivery) > maxDeliveryBuffer {
			t.Fatal("kept the buffer of a full picture")
		}
	}
}

// 傳輸層可能由不同執行緒交付；直接交付期間不可讓後來的影格先進入佇列。
type slowReader struct {
	frameReader
	entered, resume chan struct{}
}

func (l *slowReader) FrameReady(data []byte) bool {
	l.entered <- struct{}{}
	<-l.resume
	return l.frameReader.FrameReady(data)
}

func TestConcurrentFramesKeepOrder(t *testing.T) {
	v := NewViewer()
	l := &slowReader{entered: make(chan struct{}), resume: make(chan struct{})}
	l.refuse = true
	v.SetFrameListener(l)
	var done sync.WaitGroup
	done.Go(func() { v.enqueueFrame(p2p.Frame{Sequence: 1, Keyframe: true, JPEG: []byte{1}}) })
	<-l.entered
	done.Go(func() { v.enqueueFrame(p2p.Frame{Sequence: 2, JPEG: []byte{1}}) })
	select {
	case <-l.entered:
		t.Fatal("the second frame was offered before the first was settled")
	case <-time.After(50 * time.Millisecond):
	}
	close(l.resume)
	done.Wait()
	for want := uint64(1); want <= 2; want++ {
		if data := v.ReadFrame(); data == nil || binary.BigEndian.Uint64(data) != want {
			t.Fatalf("frame %d out of order: %v", want, data)
		}
	}
}

// 交付期間重新連線時，上一條連線的影格不可留給新的連線。
type closingReader struct {
	frameReader
	v *Viewer
}

func (l *closingReader) FrameReady([]byte) bool { l.v.Close(); return false }

func TestFrameOfClosedSessionIsDropped(t *testing.T) {
	v := NewViewer()
	v.SetFrameListener(&closingReader{v: v})
	v.enqueueFrame(p2p.Frame{Sequence: 1, Keyframe: true, JPEG: []byte{1}})
	if v.ReadFrame() != nil {
		t.Fatal("kept a frame of the closed session")
	}
}
