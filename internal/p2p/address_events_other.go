//go:build !darwin

package p2p

import "context"

// addressEvents 只有 macOS 使用；其他平台定期讀取位址。
func addressEvents(context.Context) <-chan struct{} { return nil }
