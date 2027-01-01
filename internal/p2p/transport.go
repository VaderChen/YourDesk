package p2p

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/interceptor"
	"github.com/pion/webrtc/v4"
	"yourdesk/internal/peertransport"
	"yourdesk/internal/signaling"
)

type transportDescription struct {
	webrtc.SessionDescription
	FilesVersion       int                  `json:"filesSessionVersion,omitempty"`
	SessionMode        string               `json:"sessionMode,omitempty"`
	NegotiationVersion int                  `json:"transportNegotiation,omitempty"`
	Capabilities       []peertransport.Mode `json:"transportCapabilities,omitempty"`
	Transport          *transportOffer      `json:"transport,omitempty"`
	Video              *VideoCapabilities   `json:"video,omitempty"`
	OfferHash          string               `json:"offerHash,omitempty"` // answer 所依據的 offer；舊版不附。
	// PathFailover 在 answer 中表示檢視端支援改道；能力公告要等加密交握完成，趕不上交握期間的改道。
	PathFailover bool `json:"pathFailover,omitempty"`
}

// answersOther 判斷 answer 是否依據另一份 offer，例如重新註冊前的那一份；套用後無法連上，
// 還會占住被控端 30 秒。舊版檢視端沒有附上時照常接受。
func answersOther(e signaling.Envelope, offer transportDescription) bool {
	var answer transportDescription
	return e.Kind == signaling.KindAnswer && e.DecodePayload(&answer) == nil && answer.OfferHash != "" && answer.OfferHash != offerHash(offer.SDP)
}

// viewerOptions 的 video 在送出 answer 前呼叫；尚未確認可接收的格式時回傳 false。
type viewerOptions struct {
	filesOnly bool
	video     func() (VideoCapabilities, bool)
}

// HostOptions enables explicit session negotiation. A host that advertises
// FilesOnly must check Peer.FilesOnly before allocating desktop resources.
type HostOptions struct {
	FilesOnly bool
	// Admit 在收到有效的回覆、開始接通之前決定是否接受；返回錯誤時將原因告知檢視端。
	Admit func(filesOnly bool) (Refusal, error)
}

func (p *Peer) FilesOnly() bool { return p.filesOnly.Load() }

func validateSessionMode(description transportDescription, filesSupported bool) error {
	switch description.SessionMode {
	case "": // Legacy desktop/terminal peers do not send a session mode.
		return nil
	case "files":
		if filesSupported && description.FilesVersion == 1 {
			return nil
		}
	}
	return errors.New("對端不支援獨立檔案傳輸工作階段，請更新兩端程式")
}

type transportOffer struct {
	Version int                `json:"version"`
	Mode    peertransport.Mode `json:"mode"`
	Secret  string             `json:"secret,omitempty"`
}

// 兩端只交換實際 IP，不使用 .local 名稱。mDNS 若啟用卻找不到可用介面，
// ICE 不會關閉已開啟的 5353 埠 socket，每次連線或重新註冊都會洩漏兩個。
func baseSettings() webrtc.SettingEngine {
	settings := webrtc.SettingEngine{}
	tuneSCTP(&settings)
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	// 經路由器的路徑須等區域網路直連有機會先成功；預設 0.5／1 秒，跨網路連線每次都要多等。
	// 再縮短會在區域網路掉一個封包時就誤選繞行路徑，見 docs/CONNECT-TIME-2026-12-25.md。
	settings.SetSrflxAcceptanceMinWait(300 * time.Millisecond)
	settings.SetPrflxAcceptanceMinWait(500 * time.Millisecond)
	settings.SetICEMaxBindingRequests(pathCheckLimit)
	settings.SetDTLSRetransmissionInterval(handshakeRetransmitInterval)
	// 加密交握預設先來回一次，確認對方真的在所宣稱的位址。加密只在 ICE 選定路徑後開始，
	// 而路徑檢查已用連線描述中的密碼確認過位址，回覆也只送往該路徑，不必重複確認。
	settings.SetDTLSInsecureSkipHelloVerify(true)
	// 將 SCTP 的初始參數放進已簽章的連線描述，省去兩次往返。對端未提供時自動改用一般交握，
	// 可與舊版互通。
	settings.EnableSctpSnap(true)
	return settings
}

// 畫面、聲音與檔案都走資料通道，不使用 RTP。不指定時 pion 會為每條連線啟動 RTP 的重傳與報告工作，
// 即使沒有媒體也每秒喚醒 12 次；桌面版與 Android 都不需要。
func newAPI(settings webrtc.SettingEngine) *webrtc.API {
	return webrtc.NewAPI(webrtc.WithSettingEngine(settings), webrtc.WithInterceptorRegistry(&interceptor.Registry{}))
}

// waiting 非 nil 時，在其結束前維持 STUN 查得的公開位址；僅供 Host 待機使用。
// paths 只用於原生傳輸；虛擬傳輸自行處理網路切換。
func newTransportPC(ctx, waiting context.Context, signal *signaling.Client, mode peertransport.Mode, host bool, offer string, paths *pathFailover) (*webrtc.PeerConnection, peertransport.Link, error) {
	link, err := peertransport.Open(ctx, mode, host, offer)
	if err != nil {
		return nil, nil, err
	}
	if link == nil {
		var pc *webrtc.PeerConnection
		{
			network, e := newDiagnosticNet()
			if e != nil {
				return nil, nil, e
			}
			if waiting != nil {
				network = &natKeepaliveNet{Net: network, waiting: waiting, interval: natKeepaliveInterval}
			}
			settings := baseSettings()
			if avoidLinkLocal(network) {
				settings.SetIPFilter(func(ip net.IP) bool { return !isLinkLocal(ip) })
			}
			if e := paths.apply(&settings, host); e != nil {
				return nil, nil, e
			}
			if host {
				network = &probeLimitNet{Net: network, paths: paths}
			} else {
				network = &publicAddressNet{Net: network, state: paths.public}
			}
			settings.SetNet(network)
			pc, err = newAPI(settings).NewPeerConnection(connectionConfig(signal))
		}
		return pc, nil, err
	}
	settings := baseSettings()
	settings.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeUDP4})
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() })
	settings.SetReceiveMTU(65535)
	mux := ice.NewUDPMuxDefault(ice.UDPMuxParams{UDPConn: link})
	settings.SetICEUDPMux(mux)
	pc, err := newAPI(settings).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		mux.Close()
		return nil, nil, err
	}
	return pc, link, nil
}

func (p *Peer) bindTransport(link peertransport.Link, mode peertransport.Mode) {
	p.transportMode = mode
	if link == nil {
		return
	}
	p.transportFlushed = make(chan struct{})
	go func() {
		<-p.Done()
		// 對端先結束時本機不一定會呼叫 Close；寫入停滯時也不能一直留著傳輸。
		select {
		case <-p.transportFlushed:
		case <-time.After(transportCloseLimit):
		}
		link.Close()
	}()
}

const (
	// Tailcat 以自己的網路堆疊非同步送出；實測寫入後立刻關閉，最後的封包幾乎必定遺失，
	// 留 20 ms 就每次送達。遺失結束通知時，對端約 30 秒後才會發現連線已結束。
	transportLinger = 100 * time.Millisecond
	// 通知最多花 200 ms 送出，加上前項仍有餘裕。
	transportCloseLimit = 500 * time.Millisecond
)

// closeConnection 通知對端並結束連線；虛擬傳輸須等通知離開本機才能關閉。
// 同時有多個呼叫者時，每一個都等到通知送出才返回，程序隨後結束也不會丟失通知。
func (p *Peer) closeConnection() error {
	p.closeOnce.Do(func() {
		p.closeErr = p.rtc().Close()
		if p.transportFlushed != nil {
			time.Sleep(transportLinger)
			close(p.transportFlushed)
		}
	})
	return p.closeErr
}

func validateTransport(description transportDescription, mode peertransport.Mode) error {
	if mode == peertransport.Native && description.Transport == nil {
		return nil
	}
	if description.Transport == nil || description.Transport.Version != 1 || description.Transport.Mode != mode || mode == peertransport.Native {
		return errors.New("兩端傳輸模式不同或版本不支援，請確認兩端的 Tailcat 模式設定")
	}
	return nil
}

// TransportMode 回報本次工作階段實際選用的虛擬傳輸，與後續偏好變更分開。
func (p *Peer) TransportMode() string {
	if p.transportMode == peertransport.Native {
		return "native"
	}
	return string(p.transportMode)
}

// 使用既有可轉送的 error envelope 承載升級要求，避免舊 Server 把它當成
// 最終 answer 清除待機 offer。Receive 已驗證密碼簽章、角色、room 與時效。
type transportRequestEnvelope struct {
	Request *transportRequest `json:"transportRequest"`
}
type transportRequest struct {
	Version   int                `json:"version"`
	Mode      peertransport.Mode `json:"mode"`
	OfferHash string             `json:"offerHash"`
}

func offerHash(sdp string) string {
	hash := sha256.Sum256([]byte(sdp))
	return hex.EncodeToString(hash[:])
}
func requestedTransport(e signaling.Envelope, description transportDescription) (peertransport.Mode, bool) {
	if e.Kind != signaling.KindError || description.Transport != nil {
		return peertransport.Native, false
	}
	var message transportRequestEnvelope
	if e.DecodePayload(&message) != nil || message.Request == nil {
		return peertransport.Native, false
	}
	request := message.Request
	if request.Version != 1 || request.Mode == peertransport.Native || !peertransport.Supports(request.Mode) || request.OfferHash != offerHash(description.SDP) {
		return peertransport.Native, false
	}
	return request.Mode, true
}

// directReplyLimit 是 IP 直連每一步等待對端回覆的時間。密碼在此之前已驗證，雙方都由程式立即回覆；
// 對端中途斷網時若一直等待，只服務一個工作階段的被控端會對其他人回覆忙碌。
// 虛擬傳輸的協商較久，另有自己的期限。僅供測試變更。
var directReplyLimit = 30 * time.Second

func directReply(ctx context.Context, signal *signaling.Client, virtual bool) (context.Context, context.CancelFunc) {
	if !signal.IsDirect() || virtual {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, directReplyLimit)
}

func receiveTransportDescription(ctx context.Context, signal *signaling.Client, preferred peertransport.Mode) (transportDescription, peertransport.Mode, error) {
	var description transportDescription
	if !peertransport.Supports(preferred) {
		return description, preferred, errors.New("不支援的傳輸模式")
	}
	first, received := directReply(ctx, signal, false)
	e, err := signal.Receive(first)
	received()
	if err != nil {
		return description, preferred, err
	}
	if e.Kind != signaling.KindOffer {
		return description, preferred, errors.New("未收到有效的傳輸配對資料")
	}
	if err = e.DecodePayload(&description); err != nil {
		return description, preferred, err
	}
	// Host 已選用虛擬通道時，未開啟偏好的 Viewer 自動配合。
	if description.Transport != nil {
		selected := description.Transport.Mode
		if !peertransport.Supports(selected) || (preferred != peertransport.Native && preferred != selected) {
			return description, preferred, errors.New("對端不支援所需的傳輸模式，請更新兩端程式")
		}
		return description, selected, validateTransport(description, selected)
	}
	if preferred == peertransport.Native {
		return description, preferred, nil
	}
	supported := false
	for _, mode := range description.Capabilities {
		if mode == preferred {
			supported = true
		}
	}
	if description.NegotiationVersion != 1 || !supported {
		return description, preferred, errors.New("對端不支援單端傳輸協商，請更新遠端程式")
	}
	previous := offerHash(description.SDP)
	request := transportRequestEnvelope{Request: &transportRequest{Version: 1, Mode: preferred, OfferHash: previous}}
	waiting, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	if err = signal.Send(waiting, signaling.KindError, request); err != nil {
		return description, preferred, err
	}
	// 忽略可能已排入佇列的舊待機 offer，只接受新的已驗證 offer；不重複提出要求。
	for {
		e, err = signal.Receive(waiting)
		if err != nil {
			return description, preferred, err
		}
		if e.Kind != signaling.KindOffer {
			return description, preferred, errors.New("傳輸協商失敗")
		}
		if err = e.DecodePayload(&description); err != nil {
			return description, preferred, err
		}
		if offerHash(description.SDP) == previous {
			continue
		}
		return description, preferred, validateTransport(description, preferred)
	}
}
