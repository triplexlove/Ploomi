package core

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// HTTPProbing probes one host:port over HTTP.
type HTTPProbing interface {
	// Probe tries http first and then https and returns what it found. It
	// must honour ctx cancellation; timeout bounds each attempt.
	Probe(ctx context.Context, host string, port uint16, timeout time.Duration) ProbeInfo
}

// DefaultProbeTimeout is the per-attempt probe timeout (1.5 s in Swift).
const DefaultProbeTimeout = 1500 * time.Millisecond

// probeBodyLimit is how much of the response body is read for the signature.
const probeBodyLimit = 64 * 1024

// HTTPProber probes with the standard library's HTTP client, like
// URLSessionHTTPProber: no proxy, no cookies, no cache, no redirect
// following, self-signed certificates accepted. The zero value is ready to
// use and is safe for concurrent use.
type HTTPProber struct {
	// Transport replaces the network layer (tests). nil means the default
	// transport described above.
	Transport http.RoundTripper

	once   sync.Once
	client *http.Client
}

func NewHTTPProber() *HTTPProber {
	return &HTTPProber{}
}

func (p *HTTPProber) getClient() *http.Client {
	p.once.Do(func() {
		transport := p.Transport
		if transport == nil {
			transport = &http.Transport{
				// Never consult proxy settings (connectionProxyDictionary = [:]).
				Proxy:       nil,
				DialContext: (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
				TLSClientConfig: &tls.Config{
					// Local dev servers use self-signed certificates; the Swift
					// prober accepts the presented trust unconditionally.
					InsecureSkipVerify: true, //nolint:gosec // intentional, see above
				},
				TLSHandshakeTimeout: 10 * time.Second,
				DisableKeepAlives:   true,
			}
		}
		p.client = &http.Client{
			Transport: transport,
			// Hand the 3xx response itself back instead of following it.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	})
	return p.client
}

// Probe tries "http" and, when that does not answer, "https".
//
// When neither answers, ProbeInfo.Responded is false and LatencyMs tells why:
// -1 means the attempt timed out, a value of 0 or more is the time it took
// to be refused or to fail.
func (p *HTTPProber) Probe(ctx context.Context, host string, port uint16, timeout time.Duration) ProbeInfo {
	if timeout <= 0 {
		timeout = DefaultProbeTimeout
	}
	plain, plainTimedOut := p.attempt(ctx, "http", host, port, timeout)
	if plain.Responded {
		return plain
	}
	secure, secureTimedOut := p.attempt(ctx, "https", host, port, timeout)
	if secure.Responded {
		return secure
	}
	last := secure
	if plainTimedOut {
		last = plain
	}
	last.timedOut = plainTimedOut || secureTimedOut
	if last.timedOut {
		last.LatencyMs = -1
	}
	return last
}

// attempt performs one GET <scheme>://host:port/ with the given timeout.
func (p *HTTPProber) attempt(ctx context.Context, scheme, host string, port uint16, timeout time.Duration) (ProbeInfo, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s://%s:%d/", scheme, host, port), nil)
	if err != nil {
		// URL(string:) returned nil in Swift: unreachable.
		return ProbeInfo{}, false
	}
	attemptCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request = request.WithContext(attemptCtx)

	start := time.Now()
	response, err := p.getClient().Do(request)
	latency := int(time.Since(start).Milliseconds())
	if err != nil {
		return ProbeInfo{LatencyMs: latency}, isTimeoutError(err, attemptCtx, ctx)
	}
	defer response.Body.Close()

	// The headers arrived, so the service is responding; a body that stalls or
	// breaks does not change that conclusion.
	body, _ := io.ReadAll(io.LimitReader(response.Body, probeBodyLimit))

	contentType := response.Header.Get("Content-Type")
	lowerType := strings.ToLower(contentType)
	lowerBody := strings.ToLower(string(body))
	isHTML := strings.Contains(lowerType, "text/html") ||
		strings.Contains(lowerBody, "<html") ||
		strings.Contains(lowerBody, "<!doctype html")
	return ProbeInfo{
		Responded:   true,
		Scheme:      scheme,
		StatusCode:  response.StatusCode,
		ContentType: contentType,
		LatencyMs:   latency,
		IsHTML:      isHTML,
		signature:   lowerType + "\n" + lowerBody,
	}, false
}

// isTimeoutError reports whether a failed request ran out of time (URLError.timedOut).
func isTimeoutError(err error, attemptCtx, parent context.Context) bool {
	if parent.Err() != nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) && attemptCtx.Err() != nil {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return netErr.Timeout()
	}
	return false
}
