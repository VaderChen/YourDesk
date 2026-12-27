package signaling

import (
	"crypto/x509"
	"errors"
	"net/http"
	"time"
)

// 訊息只在五分鐘內有效，時鐘不準的電腦（雙系統、虛擬機器、救援環境）因此完全無法連線。
// 連線服務與直連的被控端都在 HTTP 回應附上自己的時間，據此修正簽署與檢查訊息所用的時間。
const (
	// 標頭只精確到秒且包含網路延遲；差距很小時維持本機時間。
	minimumSkew = 30 * time.Second
	// 時區設錯最多相差約 26 小時。不接受更大的差距，伺服器就不能使更早的訊息重新有效。
	maximumSkew = 26 * time.Hour
	// 量測之後時鐘變動超過此值，修正不再可靠。
	clockTolerance = time.Minute
)

// peerClock 是量測當時本機時鐘與對方的差距；零值表示不修正。
type peerClock struct {
	skew    time.Duration
	local   bool      // 對方以未修正的時間簽署，回覆時也須如此。
	wall    time.Time // 量測時的系統時間。
	started time.Time // 同一時刻的單調時鐘。
}

func measureClock(header http.Header) peerClock {
	now := time.Now()
	c := peerClock{wall: now.Round(0), started: now}
	if date, err := http.ParseTime(header.Get("Date")); err == nil {
		if skew := date.Sub(now); skew.Abs() >= minimumSkew && skew.Abs() <= maximumSkew {
			c.skew = skew
		}
	}
	return c
}

func (c peerClock) now() time.Time {
	if c.local {
		return time.Now()
	}
	return time.Now().Add(c.skew)
}

// verify 檢查收到的訊息。舊版被控端以自己的時間簽署與檢查；雙方的時鐘差距相同時（例如虛擬機器與主機、
// 使用同一時間來源的電腦），修正反而使連線端認為訊息過期。符合本機時間的訊息因此仍然有效，回覆也以本機時間簽署。
// 服務保存的過期 offer 可能剛好符合本機時間，因此保留修正，依最後一份有效的訊息決定。
func (c *Client) verify(e Envelope) error {
	err := e.verify(c.secret, time.Now().Add(c.clock.skew))
	if c.clock.skew == 0 || c.role != RoleViewer || c.IsDirect() {
		return err
	}
	if errors.Is(err, ErrMessageTime) {
		if local := e.verify(c.secret, time.Now()); !errors.Is(local, ErrMessageTime) {
			c.clock.local = c.clock.local || local == nil
			return local
		}
	} else if err == nil {
		c.clock.local = false
	}
	return err
}

// certificateCurrent 檢查直連憑證的期限。憑證在被控端首次開放直連時以其時鐘建立，時鐘較快時會晚於連線端的時間；
// 直連的身分由密碼與 TLS 工作階段驗證，期限只需排除明顯無效的憑證。
func certificateCurrent(cert *x509.Certificate, now time.Time) bool {
	return !now.Add(maximumSkew).Before(cert.NotBefore) && !now.Add(-maximumSkew).After(cert.NotAfter)
}

// changed 回報量測之後系統時鐘是否經過調整，例如自動校時；電腦休眠也可能造成同樣的結果。
func (c peerClock) changed() bool {
	if c.started.IsZero() {
		return false
	}
	now := time.Now()
	return (now.Round(0).Sub(c.wall) - now.Sub(c.started)).Abs() > clockTolerance
}
