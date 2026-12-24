package p2p

import (
	"context"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/logging"
	"github.com/pion/stun/v4"
	"github.com/pion/transport/v4"
	"github.com/pion/transport/v4/vnet"
	"github.com/pion/webrtc/v4"
	"yourdesk/internal/authlog"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

func addressSet(values ...string) map[netip.Addr]bool {
	result := make(map[netip.Addr]bool)
	for _, value := range values {
		result[netip.MustParseAddr(value)] = true
	}
	return result
}

func TestOfferOutdated(t *testing.T) {
	offered := addressSet("192.168.1.5", "2001:db8::1")
	for _, tc := range []struct {
		name    string
		current map[netip.Addr]bool
		want    bool
	}{
		{"unchanged", addressSet("192.168.1.5", "2001:db8::1"), false},
		{"new-ipv6-privacy-address", addressSet("192.168.1.5", "2001:db8::1", "2001:db8::2"), false},
		{"new-ipv4-network", addressSet("192.168.1.5", "2001:db8::1", "10.0.0.8"), true},
		{"switched-wifi", addressSet("172.20.10.2"), true},
		{"offline", addressSet(), true},
	} {
		if got := offerOutdated(offered, tc.current); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}

func TestWatchNetwork(t *testing.T) {
	authlog.IsEnabled() // 紀錄工作者須在虛擬時間範圍外啟動。
	offered, switched := addressSet("192.168.1.5"), addressSet("172.20.10.2")
	for _, tc := range []struct {
		name  string
		reads []map[netip.Addr]bool // 最後一筆持續沿用；nil 代表讀取失敗。
		want  bool
	}{
		{"stable", []map[netip.Addr]bool{offered}, false},
		{"brief-flap", []map[netip.Addr]bool{switched, offered}, false},
		{"read-error", []map[netip.Addr]bool{nil}, false},
		{"switched", []map[netip.Addr]bool{offered, addressSet(), switched}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
				defer cancel()
				n, changed := 0, 0
				watchNetwork(ctx, offered, func() (map[netip.Addr]bool, error) {
					current := tc.reads[min(n, len(tc.reads)-1)]
					n++
					if current == nil {
						return nil, errors.New("unavailable")
					}
					return current, nil
				}, 5*time.Second, func() { changed++ })
				if (changed == 1) != tc.want || changed > 1 {
					t.Fatalf("changed=%d reads=%d", changed, n)
				}
			})
		})
	}
}

// 正式 Host 流程：待機中切換網路須結束舊 offer，由上層重新註冊。
func TestWaitingHostLeavesChangedNetwork(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{"yourdesk.local"}})
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			if _, _, err := c.Read(r.Context()); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("YOURDESK_TLS_CA", ca)
	var switched atomic.Bool
	read, interval := readLocalAddresses, networkWatchInterval
	defer func() { readLocalAddresses, networkWatchInterval = read, interval }()
	networkWatchInterval = 50 * time.Millisecond
	readLocalAddresses = func() (map[netip.Addr]bool, error) {
		if switched.Load() {
			return addressSet("172.20.10.2"), nil
		}
		return addressSet("192.168.1.5"), nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	sig, err := signaling.Dial(ctx, "wss"+strings.TrimPrefix(srv.URL, "https")+"/ws", "room", signaling.RoleHost, []byte("test-only"))
	if err != nil {
		t.Fatal(err)
	}
	defer sig.Close()
	result := make(chan error, 1)
	go func() {
		_, err := NewHostWithTransport(ctx, sig, peertransport.Native, nil)
		result <- err
	}()
	// ICE 收集最長 5 秒，之後仍應維持待機。
	select {
	case err := <-result:
		t.Fatalf("網路未變更卻結束待機：%v", err)
	case <-time.After(6 * time.Second):
	}
	switched.Store(true)
	select {
	case err := <-result:
		if !errors.Is(err, ErrNetworkChanged) {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("切換網路後仍沿用失效的 offer")
	}
}

// 兩端都在 port-restricted NAT 後方；映射期限縮短為 3 秒，待機 5 秒後才連線。
func TestWaitingOfferSurvivesNATExpiry(t *testing.T) {
	for _, keepalive := range []bool{false, true} {
		t.Run(map[bool]string{false: "expired-without-keepalive", true: "kept-alive"}[keepalive], func(t *testing.T) {
			var queries atomic.Int32
			host, viewer := natNetworks(t, 3*time.Second, &queries)
			waiting, answered := context.WithCancel(t.Context())
			defer answered()
			var network transport.Net = host
			if keepalive {
				network = &natKeepaliveNet{Net: host, waiting: waiting, interval: time.Second}
			}
			h, v := natPeer(t, network), natPeer(t, viewer)
			if _, err := h.CreateDataChannel(ControlChannel, nil); err != nil {
				t.Fatal(err)
			}
			offer, err := h.CreateOffer(nil)
			if err != nil {
				t.Fatal(err)
			}
			offer = gatherLocal(t, h, offer)
			time.Sleep(5 * time.Second)
			if err := v.SetRemoteDescription(offer); err != nil {
				t.Fatal(err)
			}
			answer, err := v.CreateAnswer(nil)
			if err != nil {
				t.Fatal(err)
			}
			answer = gatherLocal(t, v, answer)
			answered()
			if err := h.SetRemoteDescription(answer); err != nil {
				t.Fatal(err)
			}
			connected := false
			for deadline := time.Now().Add(5 * time.Second); !connected && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				connected = h.ConnectionState() == webrtc.PeerConnectionStateConnected && v.ConnectionState() == webrtc.PeerConnectionStateConnected
			}
			// 沒有保活的對照組必須失敗，否則此模型無法證明修正有效。
			if connected != keepalive {
				t.Fatalf("keepalive=%v connected=%v", keepalive, connected)
			}
			sent := queries.Load()
			time.Sleep(1500 * time.Millisecond)
			if queries.Load() != sent {
				t.Fatal("離開待機後仍持續查詢 STUN")
			}
		})
	}
}

func natPeer(t *testing.T, network transport.Net) *webrtc.PeerConnection {
	t.Helper()
	settings := webrtc.SettingEngine{}
	settings.SetNet(network)
	settings.SetICETimeouts(2*time.Second, 3*time.Second, 500*time.Millisecond)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{ICEServers: []webrtc.ICEServer{{URLs: []string{"stun:1.2.3.4:3478"}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	return pc
}

func gatherLocal(t *testing.T, pc *webrtc.PeerConnection, description webrtc.SessionDescription) webrtc.SessionDescription {
	t.Helper()
	gathered := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(description); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gathered:
	case <-time.After(8 * time.Second):
		t.Fatal("ICE gathering timeout")
	}
	return *pc.LocalDescription()
}

func natNetworks(t *testing.T, lifetime time.Duration, queries *atomic.Int32) (host, viewer *vnet.Net) {
	t.Helper()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	logs := logging.NewDefaultLoggerFactory()
	wan, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: "1.2.3.0/24", LoggerFactory: logs})
	check(err)
	public, err := vnet.NewNet(&vnet.NetConfig{StaticIPs: []string{"1.2.3.4"}})
	check(err)
	check(wan.AddNet(public))
	lan := func(cidr, address string) *vnet.Net {
		router, err := vnet.NewRouter(&vnet.RouterConfig{CIDR: cidr, StaticIPs: []string{address}, LoggerFactory: logs, NATType: &vnet.NATType{
			MappingBehavior: vnet.EndpointIndependent, FilteringBehavior: vnet.EndpointAddrPortDependent, MappingLifeTime: lifetime,
		}})
		check(err)
		n, err := vnet.NewNet(&vnet.NetConfig{})
		check(err)
		check(router.AddNet(n))
		check(wan.AddRouter(router))
		return n
	}
	host, viewer = lan("192.168.1.0/24", "1.2.3.10"), lan("10.0.0.0/24", "1.2.3.20")
	check(wan.Start())
	t.Cleanup(func() { _ = wan.Stop() })
	server, err := public.ListenPacket("udp4", "1.2.3.4:3478")
	check(err)
	t.Cleanup(func() { _ = server.Close() })
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, address, err := server.ReadFrom(buffer)
			if err != nil {
				return
			}
			request := &stun.Message{Raw: append([]byte(nil), buffer[:n]...)}
			if request.Decode() != nil {
				continue
			}
			queries.Add(1)
			from := address.(*net.UDPAddr)
			if reply, err := stun.Build(request, stun.BindingSuccess, &stun.XORMappedAddress{IP: from.IP, Port: from.Port}, stun.Fingerprint); err == nil {
				_, _ = server.WriteTo(reply.Raw, address)
			}
		}
	}()
	return host, viewer
}
