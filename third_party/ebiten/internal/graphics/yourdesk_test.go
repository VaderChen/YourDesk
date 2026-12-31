package graphics

import (
	"testing"
	"time"
)

// 使用中的緩衝池不可清空，閒置後則全部釋放。
func TestDropIdleBytes(t *testing.T) {
	pool := &theBytesPool
	NewManagedBytes(4<<20, func([]byte) {}).Release()
	if kept := DropIdleBytes(time.Minute); !kept || len(pool.pool) == 0 {
		t.Fatal("剛用過就清空了")
	}
	pool.used = time.Now().Add(-time.Minute)
	kept := NewManagedBytes(4<<20, func(b []byte) { b[0] = 7 }) // 取用也算使用。
	NewManagedBytes(1<<20, func([]byte) {}).Release()
	DropIdleBytes(time.Second)
	if len(pool.pool) == 0 {
		t.Error("還在使用就清空了")
	}
	pool.used = time.Now().Add(-time.Minute)
	if DropIdleBytes(time.Minute) || len(pool.pool) != 0 {
		t.Errorf("閒置後仍保留 %d 塊", len(pool.pool))
	}
	if b, release := kept.GetAndRelease(); b[0] != 7 { // 已借出的不受影響。
		t.Error("借出的緩衝被改動")
	} else {
		release()
	}
}
