package remoteaudio

import (
	"encoding/binary"
	"math"
	"time"
)

const (
	paceWindow = 5 * time.Second
	paceMemory = 60 // 最近五分鐘。
	// 緩衝低於此值時即將中斷，須補回；高於 paceHigh 且持續五分鐘才縮短，保留吸收網路停頓的餘裕。
	paceLow  = 20 * time.Millisecond
	paceHigh = 60 * time.Millisecond
	paceGoal = 40 * time.Millisecond // 與累積三包後開始播放時相同。
	// 平均緩衝已經足夠時，短暫的低點是網路停頓造成，再增加只會延後聲音。
	paceEnough = 80 * time.Millisecond
	// 每包最多加減的取樣數；約 0.2%，聽不出音高改變。
	paceStep = 2
)

// queuer 由可回報剩餘緩衝的播放裝置提供。
type queuer interface {
	queued() (time.Duration, bool)
}

// pacer 使播放速度配合來源。兩台電腦的音效時脈略有不同，長時間播放時緩衝會逐漸耗盡而反覆中斷，
// 或逐漸增加而延後聲音。緩衝正常時不改動內容。
type pacer struct {
	began   time.Time
	lowest  time.Duration
	total   time.Duration
	count   int
	history []time.Duration // 每個 paceWindow 的最低緩衝。
	pending int             // 尚待增加（正）或減少（負）的取樣數。
}

// observe 記錄排入一包聲音之前的緩衝量。
func (p *pacer) observe(depth time.Duration, now time.Time) {
	if p.count == 0 {
		p.began, p.lowest, p.total = now, depth, 0
	}
	p.count++
	p.total += depth
	p.lowest = min(p.lowest, depth)
	if now.Sub(p.began) < paceWindow {
		return
	}
	average := p.total / time.Duration(p.count)
	p.remember(p.lowest)
	change := time.Duration(0)
	if p.lowest < paceLow && average < paceEnough {
		change = paceGoal - p.lowest
	} else if lowest := p.settled(); lowest > paceHigh {
		change = paceGoal - lowest
	}
	if change == 0 {
		return
	}
	// 一次只處理到下一次檢查為止的量，避免以過時的緩衝量持續調整。
	limit := paceWindow / 500 // 每包 20 ms、每包 2 個取樣約為 0.2%。
	change = min(max(change, -limit), limit)
	p.pending = int(change * SampleRate / time.Second)
}

// drained 在緩衝用盡、即將重新累積時呼叫；先前的觀察不再適用，但五分鐘內不縮短緩衝。
func (p *pacer) drained() { p.remember(0) }

func (p *pacer) remember(lowest time.Duration) {
	if len(p.history) == paceMemory {
		p.history = append(p.history[:0], p.history[1:]...)
	}
	p.history = append(p.history, lowest)
	p.count, p.pending = 0, 0
}

// settled 回傳最近五分鐘的最低緩衝；資料不足時為 0。
func (p *pacer) settled() time.Duration {
	if len(p.history) < paceMemory {
		return 0
	}
	lowest := p.history[0]
	for _, depth := range p.history {
		lowest = min(lowest, depth)
	}
	return lowest
}

// apply 視需要稍微伸縮一包聲音，內容不變時回傳原本的資料。各包都從自己的第一個取樣開始，因此與前一包相接。
func (p *pacer) apply(pcm []byte) []byte {
	frames := len(pcm) / (2 * Channels)
	change := min(max(p.pending, -paceStep), paceStep)
	if change == 0 || frames < 8 {
		return pcm
	}
	p.pending -= change
	sample := func(i, channel int) float64 {
		i = min(max(i, 0), frames-1)
		return float64(int16(binary.LittleEndian.Uint16(pcm[(i*Channels+channel)*2:])))
	}
	size := frames + change
	out := make([]byte, size*2*Channels)
	for i := range size {
		position := float64(i) * float64(frames) / float64(size)
		at := int(position)
		t := position - float64(at)
		for channel := range Channels {
			// 以前後四個取樣作三次內插，避免線性內插使高音變鈍。
			a, b, c, d := sample(at-1, channel), sample(at, channel), sample(at+1, channel), sample(at+2, channel)
			value := b + t/2*(c-a+t*(2*a-5*b+4*c-d+t*(3*(b-c)+d-a)))
			value = math.Round(min(max(value, math.MinInt16), math.MaxInt16))
			binary.LittleEndian.PutUint16(out[(i*Channels+channel)*2:], uint16(int16(value)))
		}
	}
	return out
}
