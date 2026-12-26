package hostsession

import "time"

const (
	codecRetryDelay    = 30 * time.Second
	codecRetryMaxDelay = 10 * time.Minute
	codecRetryReset    = 30 * time.Minute // 這段時間沒有再失敗，就視為新的事件。
)

type codecFailure struct {
	worked  bool
	count   int
	last    time.Time
	blocked bool // 從未成功：此機器不支援這個格式與尺寸，不再嘗試。
	until   time.Time
}

// codecFailures 記錄這次連線中失敗的編碼配置。原本正常的硬體可能因睡眠喚醒或
// 驅動程式重設而中斷；先立即重建一次，仍失敗才改用其他格式，並逐次拉長重試間隔。
type codecFailures map[codecAttempt]*codecFailure

func (f codecFailures) entry(attempt codecAttempt) *codecFailure {
	value := f[attempt]
	if value == nil {
		value = &codecFailure{}
		f[attempt] = value
	}
	return value
}

func (f codecFailures) succeeded(attempt codecAttempt) { f.entry(attempt).worked = true }

func (f codecFailures) failed(attempt codecAttempt, now time.Time) {
	value := f.entry(attempt)
	if !value.worked {
		value.blocked = true
		return
	}
	if now.Sub(value.last) >= codecRetryReset {
		value.count = 0
	}
	value.last = now
	value.until = now
	if value.count > 0 {
		value.until = now.Add(min(codecRetryMaxDelay, codecRetryDelay<<min(value.count-1, 8)))
	}
	value.count++
}

func (f codecFailures) unavailable(attempt codecAttempt, now time.Time) bool {
	value := f[attempt]
	return value != nil && (value.blocked || now.Before(value.until))
}
