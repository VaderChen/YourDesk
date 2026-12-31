package p2p

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"
)

// 以下取自 macOS SDK 的 sys/kern_event.h、net/net_kev.h 與 sys/event.h；syscall 套件沒有提供。
const (
	systemProtocolFamily = 32         // PF_SYSTEM
	systemEventProtocol  = 1          // SYSPROTO_EVENT
	setEventFilter       = 0x800c6502 // SIOCSKEVFILT
	vendorApple          = 1          // KEV_VENDOR_APPLE
	networkClass         = 1          // KEV_NETWORK_CLASS
	ipv4Subclass         = 1          // KEV_INET_SUBCLASS
	ipv6Subclass         = 6          // KEV_INET6_SUBCLASS

	triggerEvent   = 0x01000000 // NOTE_TRIGGER
	milliseconds   = 0          // 沒有指定單位時為毫秒。
	continuousTime = 0x80       // NOTE_MACH_CONTINUOUS_TIME：睡眠期間仍計時。
)

// addressEvents 在 IP 位址增減時通知；每隔 networkRecheckInterval 也通知一次，睡眠期間仍計時，因此恢復後會立即通知。
// 位址由核心通知，系統的網路設定服務也以此得知，不需要權限。無法使用時傳回 nil，之後才失效時關閉通道，
// 兩者都由定期讀取接手。
func addressEvents(ctx context.Context) <-chan struct{} {
	return kernelEvents(ctx, networkRecheckInterval, networkClass, ipv4Subclass, ipv6Subclass)
}

func kernelEvents(ctx context.Context, tick time.Duration, class uint32, subclasses ...uint32) <-chan struct{} {
	queue, err := syscall.Kqueue()
	if err != nil {
		return nil
	}
	syscall.CloseOnExec(queue)
	descriptors := []int{queue}
	release := func() {
		for _, fd := range descriptors {
			_ = syscall.Close(fd)
		}
	}
	// Go 的計時在睡眠期間暫停，恢復後還要等完剩餘的時間；這個計時器逾期時會立即觸發。
	watched := []syscall.Kevent_t{
		{Filter: syscall.EVFILT_USER, Flags: syscall.EV_ADD | syscall.EV_CLEAR},
		{Filter: syscall.EVFILT_TIMER, Flags: syscall.EV_ADD, Fflags: milliseconds | continuousTime, Data: tick.Milliseconds()},
	}
	for _, subclass := range subclasses { // 每個 socket 只能指定一類；不篩選會被無線訊號強度等事件頻繁喚醒。
		fd, err := openKernelEvents([3]uint32{vendorApple, class, subclass})
		if err != nil {
			release()
			return nil
		}
		descriptors = append(descriptors, fd)
		watched = append(watched, syscall.Kevent_t{Ident: uint64(fd), Filter: syscall.EVFILT_READ, Flags: syscall.EV_ADD})
	}
	if _, err := syscall.Kevent(queue, watched, nil, nil); err != nil {
		release()
		return nil
	}
	events, cancelled := make(chan struct{}, 1), make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_, _ = syscall.Kevent(queue, []syscall.Kevent_t{{Filter: syscall.EVFILT_USER, Fflags: triggerEvent}}, nil, nil)
		close(cancelled)
	})
	go func() {
		defer close(events)
		defer release()
		defer func() {
			if !stop() {
				<-cancelled // 觸發完成後才能關閉 queue，避免編號已由其他檔案沿用。
			}
		}()
		buffer, ready := make([]byte, 1024), make([]syscall.Kevent_t, len(watched))
		for {
			n, err := syscall.Kevent(queue, nil, ready, nil)
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			if err != nil || ctx.Err() != nil {
				return
			}
			for _, event := range ready[:n] {
				if event.Filter != syscall.EVFILT_READ {
					continue
				}
				if n, err := syscall.Read(int(event.Ident), buffer); err != nil || n == 0 {
					return
				}
			}
			select {
			case events <- struct{}{}:
			default: // 已有尚未處理的通知。
			}
		}
	}()
	return events
}

func openKernelEvents(filter [3]uint32) (int, error) {
	syscall.ForkLock.RLock()
	fd, err := syscall.Socket(systemProtocolFamily, syscall.SOCK_RAW, systemEventProtocol)
	if err == nil {
		syscall.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return 0, os.NewSyscallError("socket", err)
	}
	if _, _, code := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), setEventFilter, uintptr(unsafe.Pointer(&filter))); code != 0 {
		_ = syscall.Close(fd)
		return 0, os.NewSyscallError("ioctl", code)
	}
	return fd, nil
}
