package clipboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"sync"
	"testing"
	"time"
)

// 模擬對端：每次要求都等一段固定時間，並記錄每個項目被要求的次數與同時進行的數量。
type smallRemote struct {
	mu           sync.Mutex
	asked        map[int]int
	active, peak int
	fail         map[int]bool // 第一次要求時失敗。
	wait         time.Duration
}

func smallContent(index, size int) []byte {
	data := make([]byte, size)
	for i := range data {
		data[i] = byte(index*31 + i)
	}
	return data
}

func (r *smallRemote) read(index int, offset int64, out []byte) (int, time.Duration, error) {
	r.mu.Lock()
	r.asked[index]++
	first := r.asked[index] == 1
	r.active++
	r.peak = max(r.peak, r.active)
	r.mu.Unlock()
	time.Sleep(r.wait)
	r.mu.Lock()
	r.active--
	r.mu.Unlock()
	if r.fail[index] && first {
		return 0, 0, errors.New("讀取失敗")
	}
	return copy(out, smallContent(index, int(offset)+len(out))[offset:]), 0, nil
}

func smallOffer(t *testing.T, sizes []int) (*pullOffer, *smallRemote) {
	s := New()
	s.clipCtx = t.Context()
	remote := &smallRemote{asked: map[int]int{}, wait: 5 * time.Millisecond}
	o := &pullOffer{id: pullID(), s: s, remote: remote.read}
	for i, size := range sizes {
		o.entries = append(o.entries, pullEntry{Name: fmt.Sprint(i), Size: int64(size), Directory: size < 0})
	}
	return o, remote
}

func TestSmallFilesAreRequestedAheadOnce(t *testing.T) {
	sizes := make([]int, 120)
	for i := range sizes {
		sizes[i] = 200 + i
	}
	sizes[20], sizes[40], sizes[60] = -1, 0, 3*smallFile // 資料夾、空檔案與大檔案
	for _, order := range []string{"依序", "亂序"} {
		t.Run(order, func(t *testing.T) {
			o, remote := smallOffer(t, sizes)
			remote.fail = map[int]bool{30: true}
			indexes := make([]int, len(sizes))
			for i := range indexes {
				indexes[i] = i
			}
			if order == "亂序" {
				rand.New(rand.NewPCG(1, 2)).Shuffle(len(indexes), func(i, j int) { indexes[i], indexes[j] = indexes[j], indexes[i] })
			}
			buffer := make([]byte, 4*smallFile)
			for _, i := range indexes {
				if sizes[i] <= 0 {
					continue
				}
				n, err := o.read(i, 0, buffer)
				if i == 30 && err != nil { // 沒有提前要求時由呼叫端自行重試。
					n, err = o.read(i, 0, buffer)
				}
				if err != nil || !bytes.Equal(buffer[:n], smallContent(i, sizes[i])) {
					t.Fatalf("第 %d 個檔案內容不符：%d %v", i, n, err)
				}
			}
			for i, size := range sizes {
				want := 1
				if size <= 0 {
					want = 0
				} else if i == 30 {
					want = 2
				}
				if remote.asked[i] != want {
					t.Errorf("第 %d 個檔案要求 %d 次，應為 %d", i, remote.asked[i], want)
				}
			}
			if remote.peak > smallMost || order == "依序" && remote.peak < 4 {
				t.Errorf("同時要求 %d 個", remote.peak)
			}
			if o.small.bytes != 0 || len(o.small.ready) != 0 {
				t.Errorf("剩餘 %d 個、%d 位元組未取用", len(o.small.ready), o.small.bytes)
			}
		})
	}
}

// 同一份清單可貼到多個位置，每次都應提前要求；中途放棄的那次不影響內容。
func TestSmallFilesAreRequestedAheadOnEveryPaste(t *testing.T) {
	sizes := make([]int, 80)
	for i := range sizes {
		sizes[i] = 300
	}
	o, remote := smallOffer(t, sizes)
	buffer := make([]byte, smallFile)
	for paste, count := range []int{80, 40, 80} {
		remote.mu.Lock()
		remote.peak = 0
		remote.mu.Unlock()
		for i := range count {
			if n, err := o.read(i, 0, buffer); err != nil || !bytes.Equal(buffer[:n], smallContent(i, 300)) {
				t.Fatalf("第 %d 次貼上的第 %d 個檔案內容不符：%v", paste+1, i, err)
			}
		}
		remote.mu.Lock()
		if remote.peak < 4 {
			t.Errorf("第 %d 次貼上最多同時要求 %d 個", paste+1, remote.peak)
		}
		remote.mu.Unlock()
	}
	if o.small.bytes != 0 || len(o.small.ready) != 0 {
		t.Errorf("剩餘 %d 個、%d 位元組未取用", len(o.small.ready), o.small.bytes)
	}
	for i, count := range remote.asked {
		if count > 3 {
			t.Errorf("第 %d 個檔案要求 %d 次", i, count)
		}
	}
}

// 預覽或開啟單一檔案不得傳輸其他檔案。
func TestFewSmallFilesDoNotRequestOthers(t *testing.T) {
	o, remote := smallOffer(t, []int{100, 100, 100, 100, 100, 100})
	for i := range smallTrigger - 1 {
		if _, err := o.read(i, 0, make([]byte, smallFile)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(20 * time.Millisecond)
	remote.mu.Lock()
	defer remote.mu.Unlock()
	if len(remote.asked) != smallTrigger-1 {
		t.Fatalf("要求了 %v", remote.asked)
	}
}

func TestSmallReadEndsWithSession(t *testing.T) {
	o, remote := smallOffer(t, []int{100, 100, 100, 100, 100, 100, 100, 100})
	ctx, cancel := context.WithCancel(t.Context())
	o.s.clipCtx = ctx
	stuck := make(chan struct{})
	defer close(stuck)
	o.remote = func(index int, offset int64, out []byte) (int, time.Duration, error) {
		if ctx.Err() != nil {
			return 0, 0, ctx.Err()
		}
		if index > 5 {
			<-stuck
			return 0, 0, io.ErrUnexpectedEOF
		}
		return remote.read(index, offset, out)
	}
	for i := range 6 {
		if _, err := o.read(i, 0, make([]byte, smallFile)); err != nil {
			t.Fatal(err)
		}
	}
	if o.small.ready[6] == nil {
		t.Fatal("未提前要求")
	}
	time.AfterFunc(20*time.Millisecond, cancel)
	started := time.Now()
	if _, err := o.read(6, 0, make([]byte, smallFile)); !errors.Is(err, context.Canceled) || time.Since(started) > 5*time.Second {
		t.Fatalf("%v 後回傳 %v", time.Since(started), err)
	}
}

// 以固定頻寬與往返時間逐一送達，確認慢速網路不放寬、出現排隊後退回並暫停試探。
func TestSmallPaceYieldsToSlowNetwork(t *testing.T) {
	const size, trip = 3000, 40 * time.Millisecond
	run := func(p *smallPace, bytesPerSecond int, at time.Time, replies int) (time.Time, int) {
		most, free := 0, at
		type request struct{ sent, done time.Time }
		var queue []request
		for range replies {
			for len(queue) < max(1, min(p.window, 1+int(p.limit())/size)) {
				start := at.Add(trip / 2)
				if free.After(start) {
					start = free
				}
				free = start.Add(size * time.Second / time.Duration(bytesPerSecond))
				queue = append(queue, request{at, free.Add(trip / 2)})
			}
			most = max(most, len(queue))
			at = queue[0].done
			p.arrive(size, at, 0)
			p.observe(queue[0].sent, at)
			queue = queue[1:]
		}
		return at, most
	}
	fast := &smallPace{window: 1}
	at, most := run(fast, 12_500_000, time.Unix(100, 0), 400) // 100 Mbps
	if !fast.fast || most != smallMost {
		t.Fatalf("快速網路最多同時要求 %d 個，fast=%v", most, fast.fast)
	}
	// 網路變慢後不可繼續排隊。
	if _, _ = run(fast, 100_000, at, 200); fast.fast || fast.window > 2 {
		t.Fatalf("變慢後仍同時要求 %d 個", fast.window)
	}
	slow := &smallPace{window: 1}
	if _, most = run(slow, 100_000, time.Unix(100, 0), 400); slow.fast || most > 1+smallProbe/size {
		t.Fatalf("慢速網路同時要求 %d 個，fast=%v", most, slow.fast)
	}
}

// 讀取失敗後再試同一個檔案，不是重新貼上；已讀過的檔案不得再要求一次。
func TestRetryAfterFailureDoesNotRequestOthersAgain(t *testing.T) {
	sizes := make([]int, 40)
	for i := range sizes {
		sizes[i] = 500
	}
	o, remote := smallOffer(t, sizes)
	remote.fail = map[int]bool{5: true}
	buffer := make([]byte, smallFile)
	for i := len(sizes) - 1; i >= 0; i-- { // 由後往前讀，後面的檔案都已讀過。
		n, err := o.read(i, 0, buffer)
		if i == 5 {
			if err == nil {
				t.Fatal("第一次讀取應失敗")
			}
			n, err = o.read(i, 0, buffer)
		}
		if err != nil || !bytes.Equal(buffer[:n], smallContent(i, sizes[i])) {
			t.Fatalf("第 %d 個檔案內容不符：%d %v", i, n, err)
		}
	}
	remote.mu.Lock()
	defer remote.mu.Unlock()
	for i := range sizes {
		if want := map[bool]int{true: 2, false: 1}[i == 5]; remote.asked[i] != want {
			t.Errorf("第 %d 個檔案要求 %d 次，應為 %d", i, remote.asked[i], want)
		}
	}
}
