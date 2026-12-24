package signaling

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type pollRoundTrip func(*http.Request) (*http.Response, error)

func (f pollRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type brokenBody struct{ io.Reader }

func (brokenBody) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func pollResponse(status int, body io.Reader) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(body), Header: http.Header{}}
}

func pollConnection(ctx context.Context, f pollRoundTrip) *httpConnection {
	return &httpConnection{base: "https://test.invalid", lifetime: ctx, cancel: func() {}, client: &http.Client{Transport: f}}
}

const pollMessage = `{"sequence":1,"message":{"kind":"offer"}}`

func TestHTTPSPollRecoversFromTemporaryFailure(t *testing.T) {
	for name, failure := range map[string]func() (*http.Response, error){
		"reset":   func() (*http.Response, error) { return nil, errors.New("connection reset by peer") },
		"gateway": func() (*http.Response, error) { return pollResponse(503, strings.NewReader("")), nil },
		"body":    func() (*http.Response, error) { return pollResponse(200, brokenBody{}), nil },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				h := pollConnection(t.Context(), func(r *http.Request) (*http.Response, error) {
					if ack := r.URL.Query().Get("ack"); ack != "0" {
						t.Fatalf("未收到訊息卻確認 ack=%s", ack)
					}
					if calls++; calls <= 3 {
						return failure()
					}
					return pollResponse(200, strings.NewReader(pollMessage)), nil
				})
				_, b, err := h.Read(t.Context())
				if err != nil || string(b) != `{"kind":"offer"}` || h.ack != 1 || calls != 4 {
					t.Fatalf("calls=%d ack=%d message=%s err=%v", calls, h.ack, b, err)
				}
			})
		})
	}
}

func TestHTTPSPollReportsLastingFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		offline := errors.New("offline")
		h := pollConnection(t.Context(), func(*http.Request) (*http.Response, error) { return nil, offline })
		_, _, err := h.Read(t.Context())
		if elapsed := time.Since(start); !errors.Is(err, offline) || elapsed < pollRecovery || elapsed > pollRecovery+2*pollRetryInterval {
			t.Fatalf("elapsed=%v err=%v", elapsed, err)
		}
	})
	// 工作階段失效、權杖無效或內容錯誤不重試，由上層立即重新註冊。
	for name, response := range map[string]func() *http.Response{
		"gone":         func() *http.Response { return pollResponse(410, strings.NewReader(`{"code":1008,"reason":"x"}`)) },
		"unauthorized": func() *http.Response { return pollResponse(401, strings.NewReader("")) },
		"malformed":    func() *http.Response { return pollResponse(200, strings.NewReader("{")) },
		"empty":        func() *http.Response { return pollResponse(200, strings.NewReader(`{"sequence":1}`)) },
		"sequence":     func() *http.Response { return pollResponse(200, strings.NewReader(`{"sequence":5,"message":{}}`)) },
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			h := pollConnection(t.Context(), func(*http.Request) (*http.Response, error) { calls++; return response(), nil })
			if _, _, err := h.Read(t.Context()); err == nil || calls != 1 || h.ack != 0 {
				t.Fatalf("calls=%d ack=%d err=%v", calls, h.ack, err)
			}
		})
	}
}

func TestHTTPSPollRetryIsCancellable(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(500*time.Millisecond, cancel)
		h := pollConnection(t.Context(), func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
		start := time.Now()
		if _, _, err := h.Read(ctx); !errors.Is(err, context.Canceled) || time.Since(start) != 500*time.Millisecond {
			t.Fatalf("elapsed=%v err=%v", time.Since(start), err)
		}
	})
}
