package parentlink

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"

	"yourdesk/internal/agentremote"
	"yourdesk/internal/optimization"
	"yourdesk/internal/security"
)

var quitRequested atomic.Bool

// QuitRequested 表示介面已要求結束；此後的連線錯誤都是取消造成的，不是連線失敗。
func QuitRequested() bool { return quitRequested.Load() }

// 密碼只經標準輸入傳入，不寫入站台資料或診斷輸出。
type passwordValue struct {
	secret string
	err    error
}

// Input 讀取主介面送來的密碼與操作；第一次呼叫 Read 時才開始讀取標準輸入。
type Input struct {
	Done     chan struct{} // 管道已關閉。
	Quit     chan struct{} // 介面要求結束；管道意外關閉時不觸發，遠端畫面不隨介面當機消失。
	Requests chan agentremote.Request
	// ProbeFPS 接收暫時提高來源 FPS 的要求；沒有畫面的連線不需要設定。
	ProbeFPS func(fps int)
	// Queued 在操作放入 Requests 後呼叫，可以不設定；定時才檢查佇列的一方不必縮短間隔。
	Queued func()

	values   chan passwordValue
	start    sync.Once
	attempts int
}

// requestCapacity 大於主介面對傳檔程序同時送出的操作上限，佇列不會因正常使用而溢出。
const requestCapacity = 128

func NewInput() *Input {
	return &Input{Done: make(chan struct{}), Quit: make(chan struct{}), values: make(chan passwordValue, 1), Requests: make(chan agentremote.Request, requestCapacity)}
}

// Read 等待有效的密碼；prompt 為真時先請主介面詢問使用者。
func (p *Input) Read(ctx context.Context, prompt bool) ([]byte, error) {
	p.start.Do(func() {
		go func() {
			defer close(p.values)
			defer close(p.Done)
			scanner := bufio.NewScanner(os.Stdin)
			scanner.Buffer(make([]byte, 1024), 65536)
			for scanner.Scan() {
				var envelope struct {
					Agent        *agentremote.Request `json:"agent"`
					ProbeFPS     *int                 `json:"probeFPS"`
					Optimization *optimization.Policy `json:"optimization"`
					Quit         bool                 `json:"quit"`
				}
				// 傳檔時每個區塊都是一行；檔案內容不逐字解析，其他訊息只解析一次。
				request, valid := agentremote.DecodeRequest(scanner.Bytes())
				if valid {
					envelope.Agent = request
				} else {
					valid = json.Unmarshal(scanner.Bytes(), &envelope) == nil
				}
				if valid && envelope.Quit {
					quitRequested.Store(true) // 須早於 quit，收到通知的一方才看得到。
					close(p.Quit)
					return
				}
				if valid && envelope.Optimization != nil {
					// 本機父程序的控制訊息不得進入密碼重試佇列。
					if optimization.Apply(*envelope.Optimization) {
						slog.Info("觀看端已接收本機解碼策略", "combinations", len(envelope.Optimization.Decoders))
					}
					continue
				}
				if valid && envelope.ProbeFPS != nil {
					if p.ProbeFPS != nil {
						p.ProbeFPS(*envelope.ProbeFPS)
					}
					continue
				}
				if valid && envelope.Agent != nil {
					select {
					case p.Requests <- *envelope.Agent:
						if p.Queued != nil {
							p.Queued()
						}
					default:
						Reply(agentremote.Response{ID: envelope.Agent.ID, Code: agentremote.CodeRequestInterrupted, Error: "操作佇列已滿"})
					}
					continue
				}
				var value struct {
					Secret string `json:"secret"`
				}
				err := json.Unmarshal(scanner.Bytes(), &value)
				if err != nil {
					err = errors.New("密碼輸入格式無效")
				}
				select {
				case p.values <- passwordValue{secret: value.Secret, err: err}:
				case <-ctx.Done():
					return
				}
			}
		}()
	})
	message := "此裝置需要連線密碼，請輸入被控端提供的密碼。"
	if p.attempts > 0 {
		message = "連線密碼不正確，請重新輸入。"
	}
	for {
		if prompt {
			Emit("password-required", message)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case value, ok := <-p.values:
			if !ok {
				return nil, errors.New("密碼輸入已取消")
			}
			if value.err != nil {
				message = value.err.Error()
				continue
			}
			secret, err := security.DecodeSecret(value.secret)
			if err != nil {
				message = err.Error()
				continue
			}
			p.attempts++
			return secret, nil
		}
	}
}

// Resolver 在密碼不正確時請使用者重新輸入。
func (p *Input) Resolver() func(context.Context) ([]byte, error) {
	return func(ctx context.Context) ([]byte, error) { return p.Read(ctx, true) }
}
