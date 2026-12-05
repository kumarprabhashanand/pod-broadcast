package transport

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/kumarprabhashanand/pod-broadcast/internal/request"
	"github.com/kumarprabhashanand/pod-broadcast/internal/target"
)

// MaxBody is how much of a response direct mode reads.
const MaxBody = 1 << 20

// Direct calls pods by IP, as the controller does from inside the cluster.
type Direct struct {
	client  *http.Client
	maxBody int64
}

// NewDirect returns a transport that keeps at most maxBody of each response. Like the API server's
// pod proxy, it doesn't verify pod certificates: they rarely name the pod's IP. It ignores
// HTTP_PROXY and similar variables, so calls and their headers never go through a proxy meant for
// traffic leaving the cluster.
func NewDirect(maxBody int64) *Direct {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	return &Direct{client: noRedirects(http.Client{Transport: t}), maxBody: maxBody}
}

func (d *Direct) Do(ctx context.Context, ep target.Endpoint, spec request.Spec) (request.Response, error) {
	addr := net.JoinHostPort(ep.Pod.Status.PodIP, strconv.Itoa(int(ep.Port)))
	resp, err := send(ctx, d.client, ep.Scheme+"://"+addr+spec.Path, spec, d.maxBody)
	return resp.Response, err
}

// noRedirects stops a pod from sending the call elsewhere.
func noRedirects(c http.Client) *http.Client {
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

type response struct {
	request.Response
	header http.Header
}

// send makes one request and reads at most maxBody of the response.
func send(ctx context.Context, c *http.Client, rawURL string, spec request.Spec, maxBody int64) (response, error) {
	req, err := http.NewRequestWithContext(ctx, spec.Method, rawURL, bytes.NewReader(spec.Body))
	if err != nil {
		return response{}, &request.FatalError{Err: err}
	}
	for _, h := range spec.Headers {
		if strings.EqualFold(h.Name, "Host") {
			req.Host = h.Value
			continue
		}
		req.Header.Set(h.Name, h.Value)
	}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return response{}, err
	}
	defer resp.Body.Close()
	// A body that breaks off still leaves a known status, and treating it as a failed connection
	// would retry a change the pod may already have made. Past maxBody, the body is read on as far as
	// MaxBody and dropped, so that closing early doesn't cut off a pod still writing its response.
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxBody-int64(len(body))))
	return response{Response: request.Response{Code: resp.StatusCode, Body: body}, header: resp.Header}, nil
}
