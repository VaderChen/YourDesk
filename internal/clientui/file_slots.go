package clientui

import (
	"context"
	"time"

	"yourdesk/internal/agentremote"
)

// 傳檔程序同時持有的操作上限。讀取與寫入各自計算，暫停下載不影響上傳；
// 上限為被控端額度的兩倍，暫停後立即繼續時不必等先前的要求全部結束。
const (
	fileBlockLimit = 2 * downloadWindow
	fileOtherLimit = 16
)

// fileSlots 是傳檔程序的名額，每項操作由等候空位起，到傳檔程序不再處理為止。
type fileSlots struct{ read, write, other chan struct{} }

func newFileSlots() *fileSlots {
	return &fileSlots{read: make(chan struct{}, fileBlockLimit), write: make(chan struct{}, fileBlockLimit), other: make(chan struct{}, fileOtherLimit)}
}

func (s *fileSlots) of(action string) chan struct{} {
	switch action {
	case "xfer.read":
		return s.read
	case "xfer.write":
		return s.write
	default:
		return s.other
	}
}

// acquireSlot 等候空位。直接拒絕會使傳輸停住：續傳需要使用者操作，上傳的後續區塊也等不到缺少的一塊。
func acquireSlot(ctx context.Context, slot chan struct{}, done <-chan struct{}) error {
	select {
	case slot <- struct{}{}:
		return nil
	case <-done:
		return errRemoteEnded
	case <-ctx.Done():
		return ctx.Err()
	}
}

// awaitAbandoned 等到傳檔程序不再處理呼叫端已放棄（例如暫停下載）的操作。
// 這段期間仍佔用傳檔程序的佇列；提早歸還名額時，反覆暫停與繼續就會使佇列溢出。
func awaitAbandoned(deadline time.Time, sent <-chan error, reply <-chan agentremote.Response, done, closed <-chan struct{}) {
	if sent != nil && <-sent != nil {
		return // 沒有寫出，不會有回覆。
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-reply:
	case <-done:
	case <-closed:
	case <-timer.C:
	}
}
