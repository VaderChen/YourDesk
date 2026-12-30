package clipboard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"yourdesk/internal/authlog"
	"yourdesk/internal/p2p"
)

// modelBoard 模擬系統剪貼簿，不讀寫使用者的內容。
type modelBoard struct {
	mu        sync.Mutex
	number    int64
	value     content
	err       error // 目前的內容無法讀取，例如過大。
	reads     int
	writes    int
	delay     time.Duration // 讀取所需時間，例如圖片轉檔。
	republish time.Duration // 模擬虛擬機器工具或剪貼簿管理程式：內容改變後重新發布相同內容。
}

func (b *modelBoard) revision() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.number
}

func (b *modelBoard) read() (content, error) {
	b.mu.Lock()
	b.reads++
	value, err, delay := b.value, b.err, b.delay
	b.mu.Unlock()
	time.Sleep(delay)
	return value, err
}

func (b *modelBoard) readText() (content, error) { return b.read() }

func (b *modelBoard) set(value content, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.number++
	b.value, b.err = value, err
}

// fill 模擬先清空再放入內容的程式：清空時序號已改變，放入內容時不再改變。
func (b *modelBoard) fill(value content) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.value = value
}

func (b *modelBoard) slow(delay time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.delay = delay
}

func (b *modelBoard) copy(text string) { b.set(content{Kind: "text", Data: []byte(text)}, nil) }

func (b *modelBoard) write(value content) error {
	b.set(content{Kind: value.Kind, Data: slices.Clone(value.Data), Paths: value.Paths}, nil)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.writes++
	if number := b.number; b.republish > 0 {
		time.AfterFunc(b.republish, func() {
			if b.revision() == number {
				b.set(value, nil)
			}
		})
	}
	return nil
}

func (b *modelBoard) publish(o *pullOffer) error {
	return b.write(content{Kind: "files", Data: []byte(o.id), Paths: []string{o.entries[0].Name}})
}

func (b *modelBoard) text() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.value.Data)
}

func (b *modelBoard) count() (reads, writes int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.reads, b.writes
}

// modelLink 是單向延遲固定、頻寬有限而不遺失的連線，與可靠通道的行為相同。
type modelLink struct {
	delay   time.Duration
	rate    int // 每秒位元組數；0 表示不限。
	out     chan modelMessage
	inbox   chan []byte
	done    chan struct{}
	control func(p2p.Control)
	old     *atomic.Bool
	sending chan struct{} // 虛擬時間不會在等待 Mutex 時前進，因此使用通道。
}

type modelMessage struct {
	at      time.Time
	data    []byte
	control p2p.Control
}

func (l *modelLink) deliver(ctx context.Context, peer *modelLink) {
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-l.out:
			time.Sleep(time.Until(m.at))
			if m.data == nil {
				peer.control(m.control)
				continue
			}
			select {
			case peer.inbox <- m.data:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (l *modelLink) SendControl(c p2p.Control) error {
	l.out <- modelMessage{at: time.Now().Add(l.delay), control: c}
	return nil
}

func (l *modelLink) SendClipboard(ctx context.Context, data []byte) error {
	if l.old.Load() && data[0] == 0 {
		var m packet
		_ = json.Unmarshal(data[1:], &m)
		m.Stamp, m.Clock = 0, 0
		data, _ = json.Marshal(m)
		data = append([]byte{0}, data...)
	}
	l.sending <- struct{}{}
	defer func() { <-l.sending }()
	if l.rate > 0 {
		time.Sleep(time.Duration(len(data)) * time.Second / time.Duration(l.rate))
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	select {
	case l.out <- modelMessage{at: time.Now().Add(l.delay), data: slices.Clone(data)}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (l *modelLink) ClipboardReady() bool             { return true }
func (l *modelLink) ClipboardFlowControlled() bool    { return true }
func (l *modelLink) ClipboardMessages() <-chan []byte { return l.inbox }
func (l *modelLink) ClipboardConsumed([]byte)         {}
func (l *modelLink) ClipboardDone() <-chan struct{}   { return l.done }
func (l *modelLink) Done() <-chan struct{}            { return l.done }

// modelPair 是互相連線的兩端：viewer 是操作的電腦，host 是遠端電腦。
type modelPair struct {
	viewer, host           *Sync
	viewerBoard, hostBoard *modelBoard
	mu                     sync.Mutex
	pasted                 func(text string) // 遠端收到貼上按鍵時，遠端剪貼簿的內容。
	copied                 func()            // 遠端收到複製按鍵。
	old                    atomic.Bool       // 模擬舊版：訊息沒有時間資訊。
}

func runModel(t *testing.T, delay time.Duration, rate int, body func(p *modelPair)) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		var wait sync.WaitGroup
		links := [2]*modelLink{}
		for i := range links {
			links[i] = &modelLink{delay: delay, rate: rate, out: make(chan modelMessage, 1<<16), inbox: make(chan []byte, 1<<12), done: make(chan struct{}), sending: make(chan struct{}, 1)}
		}
		p := &modelPair{viewerBoard: &modelBoard{}, hostBoard: &modelBoard{}}
		links[0].old, links[1].old = &p.old, &p.old
		p.viewerBoard.copy("連線前的本機內容")
		p.hostBoard.copy("連線前的遠端內容")
		p.viewer, p.host = newSync(p.viewerBoard), newSync(p.hostBoard)
		p.viewer.viewer = true
		links[0].control = func(c p2p.Control) { p.viewer.Handle(c) }
		links[1].control = func(c p2p.Control) {
			if p.host.Handle(c) || !c.Down {
				return
			}
			p.mu.Lock()
			pasted, copied := p.pasted, p.copied
			p.mu.Unlock()
			switch {
			case c.Key == "v" && pasted != nil:
				pasted(p.hostBoard.text())
			case c.Key == "c" && copied != nil:
				copied()
			}
		}
		for i := range links {
			wait.Go(func() { links[i].deliver(ctx, links[1-i]) })
		}
		wait.Go(func() { p.viewer.run(ctx, links[0]) })
		wait.Go(func() { p.host.run(ctx, links[1]) })
		time.Sleep(3 * time.Second)
		body(p)
		cancel()
		wait.Wait()
	})
}

// paste 模擬連線視窗按下貼上鍵。
func (p *modelPair) paste() {
	p.viewer.Poll(true)
	_ = p.viewer.SendControl(p2p.Control{Type: "key", Key: "v", Down: true})
	_ = p.viewer.SendControl(p2p.Control{Type: "key", Key: "v"})
}

// record 開始記錄遠端貼出的內容；taken 回傳目前的紀錄與最後一次貼出的時間。
func (p *modelPair) record() (taken func() ([]string, time.Time)) {
	var texts []string
	var last time.Time
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pasted = func(text string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		texts, last = append(texts, text), time.Now()
	}
	return func() ([]string, time.Time) {
		p.mu.Lock()
		defer p.mu.Unlock()
		return slices.Clone(texts), last
	}
}

var errModelRead = errors.New("無法讀取")

// isolateLog 避免寫入使用者的紀錄；紀錄的背景工作也須先在虛擬時間之外啟動。
func isolateLog(t *testing.T) {
	t.Setenv("YOURDESK_AUTH_LOG_DIR", t.TempDir())
	authlog.IsEnabled()
}

func TestClipboardSituations(t *testing.T) {
	isolateLog(t)
	const delay = 30 * time.Millisecond
	folder := t.TempDir()
	linked, late := filepath.Join(folder, "含連結"), filepath.Join(folder, "稍後才完成.txt")
	if err := os.Mkdir(linked, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("別處", filepath.Join(linked, "連結")); err != nil {
		t.Skip("無法建立符號連結", err)
	}
	files := func(name string) content { return content{Kind: "files", Paths: []string{name}} }
	for _, test := range []struct {
		name  string
		value content
		err   error
		most  int
	}{
		{"讀取失敗只重試數次", content{}, errModelRead, readAttempts},
		{"清空後沒有內容只重試數次", content{}, nil, readAttempts},
		{"過大的內容只讀取一次", content{}, contentError{errModelRead}, 1},
		{"過長的文字只讀取一次", content{Kind: "text", Data: make([]byte, MaxTextBytes+1)}, nil, 1},
		{"不支援的資料夾只處理一次", files(linked), nil, 1},
		{"無法讀取的檔案只重試數次", files(late), nil, snapshotAttempts},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.value.Kind == "files" && !nativePullSupported() {
				t.Skip("此平台不支援檔案")
			}
			runModel(t, delay, 0, func(p *modelPair) {
				before, _ := p.viewerBoard.count()
				p.viewerBoard.set(test.value, test.err)
				time.Sleep(time.Hour)
				if reads, _ := p.viewerBoard.count(); reads-before > test.most || reads == before {
					t.Errorf("一小時內讀取 %d 次", reads-before)
				}
				p.viewerBoard.copy("正常內容")
				time.Sleep(time.Second)
				if p.hostBoard.text() != "正常內容" {
					t.Error("之後複製的內容沒有同步")
				}
			})
		})
	}
	paste := func(p *modelPair) (keys []string) {
		arrived := make(chan string, 4)
		p.mu.Lock()
		p.pasted = func(text string) { arrived <- text }
		p.mu.Unlock()
		p.paste()
		time.Sleep(10 * time.Second)
		for len(arrived) > 0 {
			keys = append(keys, <-arrived)
		}
		return keys
	}
	t.Run("清空後稍晚才放入內容", func(t *testing.T) {
		for _, wait := range []time.Duration{20 * time.Millisecond, 300 * time.Millisecond, 3 * time.Second} {
			runModel(t, delay, 0, func(p *modelPair) {
				p.viewerBoard.copy("較早的複製")
				time.Sleep(time.Second)
				p.hostBoard.set(content{}, nil)
				time.Sleep(wait)
				p.hostBoard.fill(content{Kind: "text", Data: []byte("遠端複製")})
				time.Sleep(10 * time.Second)
				if viewer, host := p.viewerBoard.text(), p.hostBoard.text(); viewer != "遠端複製" || host != "遠端複製" {
					t.Errorf("相隔 %v：連線端為 %q，遠端為 %q", wait, viewer, host)
				}
			})
		}
	})
	t.Run("清空後稍晚才放入的內容仍比對方舊", func(t *testing.T) {
		runModel(t, delay, 0, func(p *modelPair) {
			p.hostBoard.set(content{}, nil)
			time.Sleep(300 * time.Millisecond)
			p.viewerBoard.set(content{}, nil)
			time.Sleep(300 * time.Millisecond)
			p.hostBoard.fill(content{Kind: "text", Data: []byte("較早")})
			p.viewerBoard.fill(content{Kind: "text", Data: []byte("較晚")})
			time.Sleep(10 * time.Second)
			if viewer, host := p.viewerBoard.text(), p.hostBoard.text(); viewer != "較晚" || host != "較晚" {
				t.Errorf("連線端為 %q，遠端為 %q", viewer, host)
			}
		})
	})
	t.Run("複製的檔案仍在寫入", func(t *testing.T) {
		if !nativePullSupported() {
			t.Skip("此平台不支援檔案")
		}
		runModel(t, delay, 0, func(p *modelPair) {
			p.hostBoard.set(files(late), nil)
			time.Sleep(20 * time.Second)
			if err := os.WriteFile(late, []byte("完成"), 0600); err != nil {
				t.Error(err)
			}
			time.Sleep(time.Minute)
			p.viewerBoard.mu.Lock()
			defer p.viewerBoard.mu.Unlock()
			if p.viewerBoard.value.Kind != "files" {
				t.Error("檔案寫入完成後仍沒有同步")
			}
		})
	})
	t.Run("遠端長時間讀取時貼上較舊的內容", func(t *testing.T) {
		runModel(t, delay, 0, func(p *modelPair) {
			p.hostBoard.slow(2 * maxIncoming)
			p.hostBoard.copy("遠端剛複製")
			time.Sleep(time.Second)
			if keys := paste(p); !slices.Equal(keys, []string{"遠端剛複製"}) || p.hostBoard.text() != "遠端剛複製" {
				t.Error("較舊的內容蓋掉遠端剛複製的內容", keys, p.hostBoard.text())
			}
		})
	})
	t.Run("失焦後改貼其他內容", func(t *testing.T) {
		for _, old := range []bool{false, true} {
			runModel(t, delay, 100<<10, func(p *modelPair) {
				p.old.Store(old)
				p.viewerBoard.copy(strings.Repeat("大", 200000)) // 約需 6 秒。
				time.Sleep(20 * time.Millisecond)
				p.paste()
				time.Sleep(time.Second)
				p.viewer.CancelKeys("失焦")
				p.viewerBoard.copy("之後複製")
				for _, wait := range []time.Duration{0, time.Second} { // 緊接著貼上，以及稍後再貼上一次。
					time.Sleep(wait)
					start, taken := time.Now(), p.record()
					p.paste()
					time.Sleep(20 * time.Second)
					if got, last := taken(); !slices.Equal(got, []string{"之後複製"}) || wait > 0 && last.Sub(start) > time.Second {
						t.Errorf("舊版 %v：%v 後貼出 %.12q", old, last.Sub(start), got)
					}
				}
			})
		}
	})
	t.Run("取消貼上後不再送完舊內容", func(t *testing.T) {
		runModel(t, delay, 100<<10, func(p *modelPair) {
			p.viewerBoard.copy(strings.Repeat("大", 200000))
			time.Sleep(20 * time.Millisecond)
			p.paste()
			time.Sleep(time.Second)
			p.viewer.CancelKeys("失焦")
			p.viewerBoard.copy("之後複製")
			time.Sleep(1500 * time.Millisecond)
			if p.hostBoard.text() != "之後複製" {
				t.Error("仍在傳送已不需要的內容")
			}
		})
	})
	t.Run("代理輸入文字", func(t *testing.T) {
		for _, republish := range []bool{false, true} {
			for gap := time.Duration(0); gap < 500*time.Millisecond; gap += 35 * time.Millisecond {
				runModel(t, delay, 0, func(p *modelPair) {
					taken := p.record()
					if republish { // 遠端的剪貼簿管理程式重新發布上一次輸入的文字。
						p.hostBoard.mu.Lock()
						p.hostBoard.republish = 100 * time.Millisecond
						p.hostBoard.mu.Unlock()
						if err := p.viewer.PasteAgentText(context.Background(), "第一段"); err != nil {
							t.Error(err)
						}
					} else {
						time.Sleep(gap / 3)
						p.hostBoard.copy("遠端剛複製")
					}
					time.Sleep(gap)
					err := p.viewer.PasteAgentText(context.Background(), "第二段")
					time.Sleep(time.Second)
					if got, _ := taken(); err != nil || len(got) == 0 || got[len(got)-1] != "第二段" {
						t.Errorf("重新發布 %v 間隔 %v：貼出 %q %v", republish, gap, got, err)
					}
				})
			}
		}
		runModel(t, delay, 0, func(p *modelPair) { // 遠端不斷複製其他內容。
			stop := make(chan struct{})
			go func() {
				for i := 0; ; i++ {
					select {
					case <-stop:
						return
					case <-time.After(5 * time.Millisecond):
						p.hostBoard.copy(fmt.Sprint("遠端", i))
					}
				}
			}()
			taken := p.record()
			err := p.viewer.PasteAgentText(context.Background(), "文字")
			close(stop)
			time.Sleep(time.Second)
			if got, _ := taken(); err == nil || len(got) != 0 {
				t.Error("沒有送達卻回報成功或送出貼上", err, got)
			}
		})
	})
	t.Run("遠端複製後立即貼上", func(t *testing.T) {
		runModel(t, delay, 1<<20, func(p *modelPair) {
			p.hostBoard.slow(time.Second) // 遠端的圖片仍在轉檔。
			p.hostBoard.copy("遠端截圖")
			time.Sleep(50 * time.Millisecond)
			if keys := paste(p); !slices.Equal(keys, []string{"遠端截圖"}) || p.viewerBoard.text() != "遠端截圖" {
				t.Error("連線前的本機內容蓋掉遠端剛複製的內容", keys, p.viewerBoard.text())
			}
		})
	})
	t.Run("貼上連線前的本機內容", func(t *testing.T) {
		runModel(t, delay, 0, func(p *modelPair) {
			p.hostBoard.set(content{}, nil) // 其他程式清空或放入無法辨識的內容，不算使用者的新複製。
			if keys := paste(p); !slices.Equal(keys, []string{"連線前的本機內容"}) {
				t.Error("沒有貼上本機內容", keys)
			}
		})
	})
	for _, size := range []string{"文字", "圖片"} {
		t.Run("兩端都會重新發布"+size, func(t *testing.T) {
			runModel(t, delay, 0, func(p *modelPair) {
				for _, b := range []*modelBoard{p.viewerBoard, p.hostBoard} {
					b.mu.Lock()
					b.republish = 100 * time.Millisecond
					b.mu.Unlock()
				}
				if size == "圖片" {
					var data bytes.Buffer
					_ = png.Encode(&data, image.NewGray(image.Rect(0, 0, 8, 6)))
					p.viewerBoard.set(content{Kind: "image", Data: data.Bytes()}, nil)
				} else {
					p.viewerBoard.copy("內容")
				}
				time.Sleep(time.Minute)
				if _, writes := p.hostBoard.count(); writes == 0 || writes > 2*echoTolerance {
					t.Errorf("一分鐘內寫入 %d 次", writes)
				}
				p.viewerBoard.copy("下一份")
				time.Sleep(time.Second)
				if p.hostBoard.text() != "下一份" {
					t.Error("之後複製的內容沒有同步")
				}
			})
		})
	}
	t.Run("收到後連續複製不同內容", func(t *testing.T) {
		runModel(t, delay, 0, func(p *modelPair) {
			p.viewerBoard.copy("本機")
			for i := range 2 * echoTolerance {
				time.Sleep(400 * time.Millisecond)
				p.hostBoard.copy(fmt.Sprint("遠端", i))
			}
			time.Sleep(time.Second)
			if p.viewerBoard.text() != p.hostBoard.text() {
				t.Error("不同的內容被視為重新發布", p.viewerBoard.text())
			}
		})
	})
	t.Run("讀取期間的複製仍依實際順序", func(t *testing.T) {
		runModel(t, delay, 0, func(p *modelPair) {
			p.hostBoard.slow(1500 * time.Millisecond)
			p.hostBoard.copy("遠端第一份")
			time.Sleep(300 * time.Millisecond)
			p.hostBoard.copy("遠端第二份") // 這時第一份仍在讀取。
			time.Sleep(700 * time.Millisecond)
			p.viewerBoard.copy("本機較新")
			time.Sleep(10 * time.Second)
			if p.viewerBoard.text() != "本機較新" || p.hostBoard.text() != "本機較新" {
				t.Error("較舊的內容蓋掉較新的內容", p.viewerBoard.text(), p.hostBoard.text())
			}
		})
	})
	t.Run("對方較新時不傳完大型內容", func(t *testing.T) {
		runModel(t, delay, 60<<10, func(p *modelPair) {
			p.viewerBoard.copy(strings.Repeat("大", 100000)) // 傳完約需 5 秒。
			p.viewer.nativeMu.Lock()
			p.viewer.observed = p.viewerBoard.revision()
			p.viewer.order.start(p.viewer.observed)
			p.viewer.nativeMu.Unlock()
			p.hostBoard.set(content{Data: []byte("遠端過大")}, contentError{errModelRead})
			time.Sleep(time.Second)
			arrived := make(chan string, 1)
			p.mu.Lock()
			p.pasted = func(text string) { arrived <- text }
			p.mu.Unlock()
			started := time.Now()
			p.paste()
			if text := <-arrived; text != "遠端過大" || time.Since(started) > time.Second {
				t.Error("貼上等待過久或內容錯誤", len(text), time.Since(started))
			}
		})
	})
	t.Run("傳送大型內容時按下貼上", func(t *testing.T) {
		large := strings.Repeat("大", 100000)
		for _, remote := range []bool{true, false} {
			runModel(t, delay, 100<<10, func(p *modelPair) {
				time.Sleep(10 * time.Millisecond) // 錯開每 0.25 秒一次的檢查，由貼上開始傳送。
				p.viewerBoard.copy(large)
				board, want := p.viewerBoard, large // 本機又複製其他內容，仍貼出按下時的這一份。
				if remote {
					board, want = p.hostBoard, "較新" // 遠端隨後複製的內容較新。
				}
				time.AfterFunc(300*time.Millisecond, func() { board.copy("較新") })
				time.Sleep(20 * time.Millisecond)
				started, waited := time.Now(), make(chan time.Duration, 4)
				p.mu.Lock()
				p.pasted = func(text string) {
					if text == want {
						waited <- time.Since(started)
					}
				}
				p.mu.Unlock()
				p.paste()
				time.Sleep(10 * time.Second)
				if len(waited) != 1 {
					t.Fatal("沒有貼上，或貼出錯誤的內容", remote)
				}
				if used := <-waited; remote && used > 1500*time.Millisecond {
					t.Error("遠端已有較新的內容，仍等待較舊的內容傳完", used)
				}
				time.Sleep(10 * time.Second)
				if p.viewerBoard.text() != "較新" || p.hostBoard.text() != "較新" {
					t.Error("之後兩端沒有同步", remote)
				}
			})
		}
	})
	t.Run("與舊版對端同時傳送", func(t *testing.T) {
		for _, press := range []bool{true, false} {
			for _, size := range []int{10, 60 << 10} { // 遠端的內容在本機傳送完成之前或之後送達。
				runModel(t, delay, 1<<20, func(p *modelPair) {
					p.old.Store(true)
					remote := strings.Repeat("r", size)
					time.Sleep(240 * time.Millisecond) // 兩端每 0.25 秒檢查一次，10 毫秒後同時開始傳送。
					_, before := p.hostBoard.count()
					p.hostBoard.copy(remote)
					if press {
						time.Sleep(20 * time.Millisecond)
						// 連線端還不知道遠端有新的內容，會先送出本機的舊內容。
						keys := paste(p)
						if size == 10 && !slices.Equal(keys, []string{remote}) || len(keys) != 1 {
							t.Error("貼出本機的舊內容", keys)
						}
						if keys = paste(p); !slices.Equal(keys, []string{remote}) {
							t.Error("再次貼上仍是舊內容", size, len(keys))
						}
					} else {
						p.viewerBoard.copy("本機同時複製")
					}
					time.Sleep(time.Minute)
					if p.viewerBoard.text() != p.hostBoard.text() {
						t.Error("兩端互換內容而不同", press, size)
					}
					if _, writes := p.hostBoard.count(); writes-before > 2 {
						t.Error("內容反覆來回", writes-before)
					}
				})
			}
		}
	})
	t.Run("舊版對端", func(t *testing.T) {
		runModel(t, delay, 1<<20, func(p *modelPair) {
			p.old.Store(true)
			for i := range 6 {
				text := fmt.Sprint("第", i, "份") + strings.Repeat("。", i*9000)
				if i%2 == 0 {
					p.viewerBoard.copy(text)
				} else {
					p.hostBoard.copy(text)
				}
				if keys := paste(p); !slices.Equal(keys, []string{text}) || p.viewerBoard.text() != text {
					t.Fatal("與舊版連線時沒有同步", i)
				}
			}
			// 沒有同時傳送時不必傳回，每份只寫入一次。
			if _, writes := p.hostBoard.count(); writes != 3 {
				t.Error("收到的內容又傳回對方", writes)
			}
		})
	})
}

type modelCopy struct {
	at     time.Time
	remote bool
	text   string
}

// acceptable 列出可視為最新的內容。兩端每 0.25 秒檢查一次剪貼簿，
// 不同端在這段時間與網路延遲之內的複製視為同時，任一份都正確。
func acceptable(copies []modelCopy, before time.Time, delay time.Duration) []string {
	var out []string
	for i, c := range copies {
		newest := true
		for j, d := range copies {
			tolerance := 300*time.Millisecond + delay
			if d.remote == c.remote {
				tolerance = 0
			}
			if j > i && !d.at.After(before) && d.at.After(c.at.Add(tolerance)) {
				newest = false
			}
		}
		if newest {
			out = append(out, c.text)
		}
	}
	return out
}

func clipboardRound(t *testing.T, seed uint64) (problem string) {
	random := rand.New(rand.NewPCG(seed, 7))
	delay := time.Duration(1+random.IntN(300)) * time.Millisecond
	rate := []int{0, 60 << 10, 1 << 20}[random.IntN(3)]
	runModel(t, delay, rate, func(p *modelPair) {
		var mu sync.Mutex
		var steps []string
		began := time.Now()
		note := func(format string, args ...any) {
			steps = append(steps, fmt.Sprintf("%.2f ", time.Since(began).Seconds())+fmt.Sprintf(format, args...))
		}
		fail := func(format string, args ...any) {
			if problem == "" {
				problem = fmt.Sprintf(format, args...) + fmt.Sprint(" 延遲 ", delay, " 速度 ", rate, " ", steps)
			}
		}
		copies := []modelCopy{{time.Time{}, false, p.viewerBoard.text()}, {time.Time{}, true, p.hostBoard.text()}}
		number, texts := 0, rand.New(rand.NewPCG(seed, 8)) // 由 mu 保護。
		copyTo := func(remote bool) {
			mu.Lock()
			defer mu.Unlock()
			number++
			board, name := p.viewerBoard, "本機"
			if remote {
				board, name = p.hostBoard, "遠端"
			}
			text := fmt.Sprint(name, number)
			var err error
			switch texts.IntN(8) {
			case 0:
				text, err = text+"過大", errModelRead
			case 1, 2:
				text += strings.Repeat("。", texts.IntN(60000))
			}
			copies = append(copies, modelCopy{time.Now(), remote, text})
			note("%s複製 %.12s…%d", name, text, len(text))
			board.set(content{Kind: "text", Data: []byte(text)}, err)
		}
		var pressed time.Time
		pastes := 0
		p.mu.Lock()
		p.pasted = func(text string) {
			mu.Lock()
			defer mu.Unlock()
			pastes++
			note("貼出 %.12s", text)
			if allowed := acceptable(copies, pressed, delay); !slices.Contains(allowed, text) {
				fail("貼出 %.12s", text)
			}
		}
		p.copied = func() { time.AfterFunc(20*time.Millisecond, func() { copyTo(true) }) }
		p.mu.Unlock()
		p.viewer.nativeMu.Lock()
		p.viewer.order.offset += int64(random.IntN(600)-300) * int64(time.Second)
		p.viewer.nativeMu.Unlock()
		time.Sleep(3 * time.Second)
		for range 1 + random.IntN(12) {
			switch random.IntN(8) {
			case 0:
				copyTo(false)
			case 1:
				copyTo(true)
			case 2:
				mu.Lock()
				note("按下遠端複製")
				mu.Unlock()
				_ = p.viewer.SendCopyControl(p2p.Control{Type: "key", Key: "c", Down: true})
				time.Sleep(60 * time.Millisecond)
			case 3, 4:
				mu.Lock()
				note("按下貼上")
				pressed, pastes = time.Now(), 0
				// 本機的內容無法傳送時不會貼上，避免貼出遠端的舊內容。
				unreadable := strings.HasSuffix(p.viewerBoard.text(), "過大")
				mu.Unlock()
				p.paste()
				time.Sleep(8 * time.Second)
				mu.Lock()
				if pastes != 1 && !unreadable {
					fail("貼上 %d 次", pastes)
				}
				mu.Unlock()
			case 5: // 貼上後很快失焦，在本機複製其他內容再貼上。
				mu.Lock()
				note("貼上後失焦")
				pressed, pastes = time.Now(), 0
				mu.Unlock()
				p.paste()
				time.Sleep(time.Duration(random.IntN(1500)) * time.Millisecond)
				p.viewer.CancelKeys("失焦")
				time.Sleep(delay + 50*time.Millisecond) // 已送出的按鍵先到達。
				copyTo(false)
				time.Sleep(time.Duration(random.IntN(1000)) * time.Millisecond)
				mu.Lock()
				note("再次貼上")
				pressed, pastes = time.Now(), 0
				unreadable := strings.HasSuffix(p.viewerBoard.text(), "過大")
				mu.Unlock()
				p.paste()
				time.Sleep(12 * time.Second)
				mu.Lock()
				if pastes != 1 && !unreadable {
					fail("失焦後貼上 %d 次", pastes)
				}
				mu.Unlock()
			case 6:
				p.viewer.CancelKeys("失焦")
			default:
				p.viewerBoard.slow(time.Duration(random.IntN(3)) * 300 * time.Millisecond)
				p.hostBoard.slow(time.Duration(random.IntN(3)) * 300 * time.Millisecond)
			}
			time.Sleep(time.Duration(random.IntN(1<<random.IntN(12))) * time.Millisecond)
		}
		time.Sleep(90 * time.Second)
		mu.Lock()
		defer mu.Unlock()
		allowed := acceptable(copies, time.Now(), delay)
		viewer, host := p.viewerBoard.text(), p.hostBoard.text()
		last := copies[len(copies)-1]
		switch {
		case len(copies) == 2:
		case strings.HasSuffix(last.text, "過大") || slices.ContainsFunc(allowed, func(s string) bool { return strings.HasSuffix(s, "過大") }):
			// 無法傳送的內容留在複製它的那一端，不會被較舊的內容蓋掉。
			if !slices.Contains(allowed, viewer) && !slices.Contains(allowed, host) {
				fail("最新的內容消失：本機 %.12s 遠端 %.12s", viewer, host)
			}
		case viewer != host:
			fail("兩端不同：本機 %.12s 遠端 %.12s", viewer, host)
		case !slices.Contains(allowed, viewer):
			fail("停在舊內容：%.12s", viewer)
		}
	})
	return problem
}

func TestClipboardOrderIsConsistent(t *testing.T) {
	isolateLog(t)
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(previous)
	rounds := 400
	if testing.Short() {
		rounds = 100
	}
	for round := range rounds {
		if problem := clipboardRound(t, uint64(round)); problem != "" {
			t.Fatalf("第 %d 輪：%s", round, problem)
		}
	}
}
