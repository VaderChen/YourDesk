package clientui

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// 檔案區塊會同時送出；佇列須容納全部額度，另留給焦點、策略與結束等控制訊息，
// 否則管道短暫停頓就會拒絕區塊，使傳輸中斷。
const processInputCapacity = 2*fileBlockLimit + fileOtherLimit + 16

// processInputTimeout 是等候寫入與實際寫入各自的上限；子程序超過此時間不讀取，視為已無回應。
const processInputTimeout = 10 * time.Second

var errProcessInputBusy = errors.New("子程序控制佇列已滿，請稍後重試")

type processInputMessage struct {
	ctx      context.Context // 取消後不再寫入；已開始寫入的不受影響。
	deadline time.Time       // 在此之前沒有輪到就放棄。
	data     []byte
	result   chan error
}

// 每個子程序只有一個寫入者。Write 只入列，不能在 server.mu 內等待管線；
// Send 供需要確認傳送的呼叫者在鎖外等待。已開始寫入的訊息一定寫完，避免半筆 JSON
// 與後續命令拼接；呼叫端取消（例如暫停下載）只讓 Send 立即返回，不可關閉管線，
// 否則整條連線會隨之結束。寫入持續阻塞時才關閉；os/exec 的 StdinPipe.Close 會解除阻塞。
type processInput struct {
	mu      sync.Mutex
	closed  bool
	pipe    io.WriteCloser
	queue   chan processInputMessage
	done    chan struct{}
	stopped chan struct{}
	stalled chan struct{} // 因子程序不讀取而關閉管線。
}

func newProcessInput(pipe io.WriteCloser) *processInput {
	w := &processInput{pipe: pipe, queue: make(chan processInputMessage, processInputCapacity), done: make(chan struct{}), stopped: make(chan struct{}), stalled: make(chan struct{})}
	go w.run()
	return w
}

func (w *processInput) enqueue(ctx context.Context, data []byte) (<-chan error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) > 65536 {
		return nil, errors.New("子程序控制訊息過長")
	}
	m := processInputMessage{ctx: ctx, deadline: time.Now().Add(processInputTimeout), data: append([]byte(nil), data...), result: make(chan error, 1)}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil, io.ErrClosedPipe
	}
	select {
	case w.queue <- m:
		return m.result, nil
	default:
		return nil, errProcessInputBusy
	}
}

func (w *processInput) Write(data []byte) (int, error) {
	_, err := w.enqueue(context.Background(), data)
	if err != nil {
		return 0, err
	}
	return len(data), nil
}

func (w *processInput) Send(ctx context.Context, data []byte) error {
	result, err := w.enqueue(ctx, data)
	if err != nil {
		return err
	}
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-w.done:
		return io.ErrClosedPipe
	}
}

func (w *processInput) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.done)
	w.mu.Unlock()
	return w.pipe.Close()
}

func (w *processInput) run() {
	defer close(w.stopped)
	defer func() {
		for {
			select {
			case m := <-w.queue:
				m.result <- io.ErrClosedPipe
			default:
				return
			}
		}
	}()
	for {
		select {
		case <-w.done:
			return
		case m := <-w.queue:
			err := m.ctx.Err()
			if err == nil && !time.Now().Before(m.deadline) {
				err = context.DeadlineExceeded
			}
			if err != nil {
				m.result <- err
				continue
			}
			stalled := time.AfterFunc(processInputTimeout, func() {
				close(w.stalled) // 寫入隨即失敗並結束迴圈，不會再次執行。
				_ = w.Close()
			})
			n, err := w.pipe.Write(m.data)
			stalled.Stop()
			if err == nil && n != len(m.data) {
				err = io.ErrShortWrite
			}
			m.result <- err
			if err != nil {
				_ = w.Close()
				return
			}
		}
	}
}
