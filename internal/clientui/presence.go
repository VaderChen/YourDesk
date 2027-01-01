package clientui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"time"
	"yourdesk/internal/prelogin"
	"yourdesk/internal/security"
	"yourdesk/internal/signaling"
)

const (
	// 介面顯示時每 5 秒查詢；超過這段時間沒有查詢，可能經歷休眠或換網路，舊連線不再可信。
	presenceIdle = 30 * time.Second
	// 定期重建，讓系統憑證與名稱解析的變更生效。
	presenceMaxAge = 10 * time.Minute
)

// presenceConnections 讓定期上線查詢重用 TLS 連線，不必每次重新交握。
// 每個伺服器各自獨立，其中一個離線時不影響其他伺服器。
type presenceConnections struct {
	mu      sync.Mutex
	servers map[string]*presenceConnection
}

type presenceConnection struct {
	client        *http.Client
	created, used time.Time
}

// get 回傳 signal 可用的連線，以及它是否曾經用過。
func (p *presenceConnections) get(signal string, now time.Time) (*http.Client, bool, error) {
	now = now.Round(0) // 單調時鐘在休眠期間可能停止，以實際時間判斷閒置。
	p.mu.Lock()
	defer p.mu.Unlock()
	for name, c := range p.servers {
		if now.Sub(c.used) >= presenceIdle || now.Sub(c.created) >= presenceMaxAge || now.Before(c.used) {
			c.client.CloseIdleConnections()
			delete(p.servers, name)
		}
	}
	if c := p.servers[signal]; c != nil {
		c.used = now
		return c.client, true, nil
	}
	client, err := security.TLSHTTPClient(3 * time.Second)
	if err != nil {
		return nil, false, err
	}
	if p.servers == nil {
		p.servers = make(map[string]*presenceConnection)
	}
	p.servers[signal] = &presenceConnection{client: client, created: now, used: now}
	return client, false, nil
}

// drop 捨棄失敗的連線；其他查詢已換成新連線時不受影響。
func (p *presenceConnections) drop(signal string, client *http.Client) {
	p.mu.Lock()
	if c := p.servers[signal]; c != nil && c.client == client {
		delete(p.servers, signal)
	}
	p.mu.Unlock()
	client.CloseIdleConnections()
}

var presenceClients presenceConnections

// requestPresence 在重用的連線沒有任何回應時換新連線重試一次，避免把失效的舊連線當成對方離線。
// 伺服器有回應但拒絕要求時，連線仍可用，不重試；answered 回報是否收到過回應。
func requestPresence(ctx context.Context, signal string, body []byte) (response *http.Response, answered bool, err error) {
	var replied atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { replied.Store(true) }})
	for {
		client, reused, err := presenceClients.get(signal, time.Now())
		if err != nil {
			return nil, false, err
		}
		response, err := security.SignalHTTPRequest(ctx, client, signal, "POST", "/presence", body)
		if err == nil {
			return response, true, nil
		}
		if replied.Load() || ctx.Err() != nil {
			return nil, replied.Load(), err
		}
		presenceClients.drop(signal, client)
		if !reused {
			return nil, false, err
		}
	}
}

type presence struct {
	Online       *bool                       `json:"online"`
	Capabilities *signaling.HostCapabilities `json:"capabilities,omitempty"`
}

type localPresence struct {
	Room string `json:"room"`
	presence
}

// 安裝模式不代表 Host 已註冊；本機與站台使用同一個配對伺服器在線查詢。
func (s *server) serveLocalPresence(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	service := s.preloginState()
	target := localPresenceTarget(s.info["room"], s.options.Signal, service)
	s.mu.Unlock()
	result := localPresence{Room: target.Room}
	if target.Room != "" {
		result.presence = queryPresence(r.Context(), []Site{target})[target.ID]
	}
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, result)
}

func localPresenceTarget(room, signal string, service prelogin.State) Site {
	if service.Managed() {
		room = service.Room // 缺少服務 ID 時不能拿普通使用者 ID 假裝服務可用。
	}
	return Site{ID: "host", Room: room, Signal: signal}
}

// presence 同時查詢各站台與本機的上線狀態，使用同一個伺服器時只需要一次要求。
func (s *server) presence(ctx context.Context) map[string]any {
	const local = "\x00local" // 不會與站台的 ID 相同。
	s.mu.Lock()
	target := localPresenceTarget(s.info["room"], s.options.Signal, s.preloginState())
	sites := append([]Site(nil), s.library.Sites...)
	s.mu.Unlock()
	target.ID = local
	if target.Room != "" {
		sites = append(sites, target)
	}
	states := queryPresence(ctx, sites)
	own := localPresence{Room: target.Room, presence: states[local]}
	delete(states, local)
	return map[string]any{"sites": states, "local": own}
}

func (s *server) servePresence(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sites := append([]Site(nil), s.library.Sites...)
	s.mu.Unlock()
	states := queryPresence(r.Context(), sites)
	w.Header().Set("Cache-Control", "no-store")
	respond(w, 200, states)
}

func queryPresence(ctx context.Context, sites []Site) map[string]presence {
	states := make(map[string]presence, len(sites))
	groups := make(map[string][]Site)
	for _, site := range sites {
		states[site.ID] = presence{}
		if _, direct := signaling.DirectAddress(site.Room); direct {
			continue
		}
		groups[site.Signal] = append(groups[site.Signal], site)
	}
	var mu sync.Mutex
	var pending sync.WaitGroup
	slots := make(chan struct{}, 4)
	for signal, group := range groups {
		pending.Add(1)
		go func(signal string, group []Site) {
			defer pending.Done()
			select {
			case slots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-slots }()
			for start := 0; start < len(group); start += 256 {
				batch := group[start:min(start+256, len(group))]
				rooms := make([]string, 0, len(batch))
				for _, site := range batch {
					rooms = append(rooms, site.Room)
				}
				body, _ := json.Marshal(map[string]any{"rooms": rooms, "details": true})
				response, answered, err := requestPresence(ctx, signal, body)
				if err != nil && answered {
					// 舊 Server 可能拒絕 details；共用 HTTP 層已關閉失敗回應。沒有回應則不是
					// 格式問題，不再等待一次逾時，其他站台的狀態也不必陪著等。
					body, _ = json.Marshal(map[string]any{"rooms": rooms})
					response, _, err = requestPresence(ctx, signal, body)
				}
				if err != nil {
					return
				}
				var result map[string]json.RawMessage
				if response.StatusCode == 200 {
					err = json.NewDecoder(io.LimitReader(response.Body, 1024*1024)).Decode(&result)
				}
				// 讀完剩餘內容，連線才能重用。
				_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64*1024))
				response.Body.Close()
				if response.StatusCode != 200 || err != nil {
					return
				}
				mu.Lock()
				for _, site := range batch {
					if value, ok := result[site.Room]; ok {
						var item presence
						if json.Unmarshal(value, &item) != nil {
							var online bool
							if json.Unmarshal(value, &online) != nil {
								continue
							}
							item.Online = &online
						}
						if item.Capabilities != nil && item.Capabilities.Schema != 1 {
							item.Capabilities = nil
						}
						states[site.ID] = item
					}
				}
				mu.Unlock()
			}
		}(signal, group)
	}
	pending.Wait()
	return states
}
