package clipboard

import (
	"context"

	"yourdesk/internal/p2p"
)

// board 是系統剪貼簿。測試以模擬的剪貼簿取代，不讀寫使用者的內容。
type board interface {
	revision() int64
	read() (content, error)
	readText() (content, error)
	write(content) error
	publish(*pullOffer) error
}

type systemBoard struct{}

func (systemBoard) revision() int64                { return nativeRevision() }
func (systemBoard) read() (content, error)         { return readContent() }
func (systemBoard) readText() (content, error)     { return readLegacyText() }
func (systemBoard) write(value content) error      { return writeContent(value) }
func (systemBoard) publish(offer *pullOffer) error { return nativePublishOffer(offer) }

// link 是同步所需的連線功能，由 *p2p.Peer 提供。
type link interface {
	SendControl(p2p.Control) error
	SendClipboard(context.Context, []byte) error
	ClipboardReady() bool
	ClipboardFlowControlled() bool
	ClipboardMessages() <-chan []byte
	ClipboardConsumed([]byte)
	ClipboardDone() <-chan struct{}
	Done() <-chan struct{}
}
