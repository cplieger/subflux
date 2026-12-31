package errtext_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/json/jsontext"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/cplieger/go/core/jsonx"
	"github.com/cplieger/go/httpclient/v2"
	"github.com/cplieger/go/ssrf/v2"
	"github.com/cplieger/subflux/internal/errtext"
)

// own is a Sentence over a field and what it wraps.
type own struct {
	err  error
	name string
}

func (e *own) Error() string { return e.Said().String() }
func (e *own) Unwrap() error { return e.err }
func (e *own) Said() errtext.Said {
	return errtext.Say("own %s: %w", errtext.Own(e.name), e.err)
}

// cutStream is jsontext's error for a value its reader ends inside, which
// wraps io.ErrUnexpectedEOF.
func cutStream(t *testing.T) error {
	t.Helper()
	_, err := jsontext.NewDecoder(strings.NewReader(`{"MARKER":`)).ReadValue()
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("ReadValue error %v, want one wrapping io.ErrUnexpectedEOF", err)
	}
	return err
}

func decodeErr(t *testing.T, body string, into any) error {
	t.Helper()
	err := json.Unmarshal([]byte(body), into)
	if err == nil {
		t.Fatalf("decoding %q succeeded", body)
	}
	return err
}

var errNamed = errors.New("MARKER: a library's sentinel")

func namedWords(err error) (errtext.Said, bool) {
	if !errors.Is(err, errNamed) {
		return errtext.Said{}, false
	}
	if e, ok := errors.AsType[syscall.Errno](err); ok {
		return errtext.Say("the named thing failed: %s", errtext.Own(e.Error())), true
	}
	return errtext.Say("the named thing failed"), true
}

// otherWords names what namedWords names in other words, so a Line shows
// which of two nested Wraps it took.
func otherWords(err error) (errtext.Said, bool) {
	if !errors.Is(err, errNamed) {
		return errtext.Said{}, false
	}
	return errtext.Say("the other thing failed"), true
}

// namedErrno is a library error matching errNamed and wrapping an errno, as
// bolttable's commit error wraps bbolt's.
type namedErrno struct{ errno syscall.Errno }

func (namedErrno) Error() string        { return "MARKER" }
func (e namedErrno) Unwrap() error      { return e.errno }
func (namedErrno) Is(target error) bool { return target == errNamed }

// ssrfRefusal is ssrf's own refusal of raw, whose Host, or else Value, holds
// MARKER, so Line is seen leaving out what the library boxed.
func ssrfRefusal(t *testing.T, raw string, inHost bool) error {
	t.Helper()
	e, ok := errors.AsType[*ssrf.Error](ssrf.ValidateURL(raw))
	if !ok {
		t.Fatalf("ValidateURL(%q) = %v, want a refusal", raw, e)
	}
	boxed := e.Value()
	if inHost {
		boxed = e.Host()
	}
	if !strings.Contains(strings.ToUpper(boxed), "MARKER") {
		t.Fatalf("ValidateURL(%q): host %q, value %q, want MARKER in the one asked for", raw, e.Host(), e.Value())
	}
	return e
}

func TestLineRendersTypedFactsOnly(t *testing.T) {
	marker := errors.New("MARKER")
	nestedWraps := errtext.Wrap(errtext.Wrap(errNamed, namedWords), otherWords)
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	cases := map[string]struct {
		err  error
		want string
	}{
		"nil":                        {nil, ""},
		"an untyped error":           {marker, "an unexpected error"},
		"an untyped wrap":            {fmt.Errorf("dial https://u:MARKER@h: %w", marker), "an unexpected error"},
		"an own sentence":            {fmt.Errorf("MARKER: %w", &own{name: "scan", err: context.Canceled}), "own scan: canceled"},
		"a cancel":                   {fmt.Errorf("MARKER: %w", context.Canceled), "canceled"},
		"a deadline":                 {fmt.Errorf("MARKER: %w", context.DeadlineExceeded), "deadline exceeded"},
		"a path error":               {&fs.PathError{Op: "open", Path: "/srv/MARKER", Err: syscall.ENOENT}, "could not open the file: no such file or directory"},
		"a path error without errno": {&fs.PathError{Op: "open", Path: "/srv/MARKER", Err: marker}, "could not open the file: an unexpected error"},
		"a link error":               {&os.LinkError{Op: "rename", Old: "/MARKER", New: "/MARKER2", Err: syscall.EXDEV}, "could not rename the file: invalid cross-device link"},
		"a syscall error":            {os.NewSyscallError("fsync", syscall.EIO), "could not flush the file to disk: input/output error"},
		"a openfdat path error":      {&fs.PathError{Op: "openfdat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not open the file: input/output error"},
		"a readfile path error":      {&fs.PathError{Op: "readfile", Path: "/srv/MARKER", Err: syscall.EIO}, "could not read the file: input/output error"},
		"a statat path error":        {&fs.PathError{Op: "statat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not read the file's details: input/output error"},
		"a readdirnames path error":  {&fs.PathError{Op: "readdirnames", Path: "/srv/MARKER", Err: syscall.EIO}, "could not read the folder: input/output error"},
		"a removeat path error":      {&fs.PathError{Op: "removeat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not remove the file: input/output error"},
		"a RemoveAll path error":     {&fs.PathError{Op: "RemoveAll", Path: "/srv/MARKER", Err: syscall.EIO}, "could not remove the file: input/output error"},
		"a readlinkat path error":    {&fs.PathError{Op: "readlinkat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not read the symbolic link: input/output error"},
		"a chmodat path error":       {&fs.PathError{Op: "chmodat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not change the file's permissions: input/output error"},
		"a chownat path error":       {&fs.PathError{Op: "chownat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not change the file's owner: input/output error"},
		"a lchownat path error":      {&fs.PathError{Op: "lchownat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not change the file's owner: input/output error"},
		"a chtimesat path error":     {&fs.PathError{Op: "chtimesat", Path: "/srv/MARKER", Err: syscall.EIO}, "could not set the file's times: input/output error"},
		"an unknown path operation":  {&fs.PathError{Op: "MARKER", Path: "/srv/MARKER", Err: syscall.EIO}, "a file operation failed: input/output error"},
		"an unknown syscall":         {os.NewSyscallError("MARKER", syscall.EIO), "a system call failed: input/output error"},
		"a bare errno":               {fmt.Errorf("MARKER: %w", syscall.ENOSPC), "no space left on device"},
		"an fs sentinel":             {fmt.Errorf("MARKER %s: %w", "/srv/MARKER", fs.ErrExist), "file already exists"},
		"a JSON syntax error":        {decodeErr(t, `{MARKER`, new(map[string]int)), "invalid JSON at byte 2"},
		"a withheld JSON position":   {&json.SyntaxError{Offset: 0}, "invalid JSON"},
		"a JSON type error":          {decodeErr(t, `{"MARKER":"MARKER"}`, new(map[string]int)), "a JSON string where a number belongs at byte 18"},
		"a cut JSON stream":          {cutStream(t), "unexpected end of input"},
		"an ssrf refusal":            {fmt.Errorf("MARKER: %w", ssrf.NewError(ssrf.KindNonPublicIP, "MARKER", marker)), "The address is not public, and only public ones are allowed"},
		"an ssrf refusal's host":     {ssrfRefusal(t, "https://MARKER/", true), "The server's name has no dot, which is not allowed"},
		"an ssrf refusal's value":    {ssrfRefusal(t, "https://[fe80::1%25MARKER]/", false), "The server's name is not a valid name"},
		"an ssrf scheme refusal":     {ssrfRefusal(t, "MARKER://h.example/", false), "The address uses a protocol that is not allowed"},
		"an ssrf failed lookup":      {fmt.Errorf("MARKER: %w", ssrf.NewError(ssrf.KindDNSFailed, "MARKER", &net.DNSError{Name: "MARKER.example", Err: "MARKER", IsTimeout: true, UnwrapErr: context.DeadlineExceeded})), "The name server did not answer in time"},
		"an ssrf proxy failure":      {fmt.Errorf("MARKER: %w", &ssrf.ProxyError{Reason: ssrf.ProxyAuthRequired}), "The proxy wants a login, or did not accept the one it got"},
		"an ssrf proxy outage":       {fmt.Errorf("MARKER: %w", &ssrf.ProxyError{Reason: ssrf.ProxyUnavailable}), "The proxy could not reach the server"},
		"a proxy refusing the dial":  {proxyConnect(&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{Port: 1}, Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}}), "The proxy could not be reached"},
		"a proxy name not resolving": {proxyConnect(&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "MARKER.invalid", Err: "MARKER"}}), "The proxy's name could not be looked up"},
		"a proxy's TLS failing":      {proxyConnect(&tls.CertificateVerificationError{Err: x509.UnknownAuthorityError{}}), "The secure connection to the proxy failed"},
		"a proxy dial timing out":    {proxyConnect(dialErr(t.Context(), time.Now().Add(-time.Second))), "The proxy did not answer in time"},
		"a proxy dial canceled":      {proxyConnect(dialErr(canceled, time.Time{})), "canceled"},
		"a proxy resetting the dial": {proxyConnect(&net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}}), "The proxy closed the connection"},
		"a DNS failure":              {&net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "MARKER.invalid", Err: "MARKER"}}, "The server's name could not be looked up"},
		"a refusal":                  {&net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{Port: 1}, Err: syscall.ECONNREFUSED}, "Nothing answers at the server's address and port"},
		"a connection reset":         {&net.OpError{Op: "read", Net: "tcp", Err: &os.SyscallError{Syscall: "read", Err: syscall.ECONNRESET}}, "The connection ended before the answer was complete"},
		"a call's deadline":          {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: context.DeadlineExceeded}, "No answer came in time"},
		"a canceled call":            {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: context.Canceled}, "canceled"},
		"a canceled lookup":          {ssrf.NewError(ssrf.KindDNSFailed, "MARKER", context.Canceled), "canceled"},
		"an ssrf proxy setting":      {&ssrf.ProxyError{Reason: ssrf.ProxySchemeRefused}, "This kind of proxy cannot be used here"},
		"an answer not in HTTP":      {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: errors.New(`malformed HTTP response "MARKER"`)}, "The server's answer is not valid HTTP"},
		"an untyped call failure":    {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: marker}, "an unexpected error"},
		"an untyped socket failure":  {&net.OpError{Op: "read", Net: "tcp", Err: marker}, "an unexpected error"},
		"a cut answer":               {fmt.Errorf("MARKER: %w", io.ErrUnexpectedEOF), "unexpected end of input"},
		"an end of input":            {fmt.Errorf("MARKER: %w", io.EOF), "end of input"},
		"an unparsable Location":     {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: errors.New(`failed to parse Location header "%zz?token=MARKER": invalid URL escape "%zz"`)}, "the redirect's Location header does not parse"},
		"a join":                     {errors.Join(errtext.New("one"), marker, &fs.PathError{Op: "open", Path: "/MARKER", Err: syscall.ENOENT}), "one; an unexpected error; could not open the file: no such file or directory"},
		"a two-%w wrap":              {fmt.Errorf("MARKER %w %w", errtext.New("one"), context.Canceled), "one; canceled"},
		"an unwrapped sentinel":      {fmt.Errorf("MARKER: %w", errNamed), "an unexpected error"},
		"a wrapped sentinel":         {errtext.Wrap(fmt.Errorf("MARKER: %w", errNamed), namedWords), "the named thing failed"},
		"a wrapped errno":            {errtext.Wrap(namedErrno{syscall.ENOSPC}, namedWords), "the named thing failed: no space left on device"},
		"a wrapped two-%w wrap":      {errtext.Wrap(fmt.Errorf("%w: %w", errNamed, syscall.EIO), namedWords), "the named thing failed: input/output error"},
		"a wrapped nested join":      {errtext.Wrap(fmt.Errorf("%w: %w", errNamed, fmt.Errorf("%w: %w", marker, syscall.EIO)), namedWords), "the named thing failed: input/output error"},
		"own words in a Wrap's join": {errtext.Wrap(fmt.Errorf("%w: %w", errNamed, errtext.New("own words")), namedWords), "the named thing failed; own words"},
		"a wrap under a wrap":        {fmt.Errorf("MARKER: %w", errtext.Wrap(errNamed, namedWords)), "the named thing failed"},
		"nested Wraps":               {nestedWraps, "the named thing failed"},
		"nested Wraps under a wrap":  {fmt.Errorf("MARKER: %w", nestedWraps), "the named thing failed"},
		"a Wrap in a join's branch":  {errtext.Wrap(errors.Join(fmt.Errorf("MARKER: %w", errtext.Wrap(errNamed, namedWords)), fmt.Errorf("MARKER: %w", errNamed)), otherWords), "the named thing failed; the other thing failed"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := errtext.Line(c.err); got != c.want {
				t.Errorf("Line = %q, want %q", got, c.want)
			}
		})
	}
}

// TestLineNamesEachProxyTunnelAnswer sends a request through an
// httpclient-built transport to a proxy answering CONNECT with each refusal,
// its login, address and answer text kept out of the line.
func TestLineNamesEachProxyTunnelAnswer(t *testing.T) {
	cases := map[string]struct {
		status int
		want   string
	}{
		"a 407":         {http.StatusProxyAuthRequired, "The proxy wants a login, or did not accept the one it got"},
		"a 403":         {http.StatusForbidden, "The proxy refused to connect to the server"},
		"a 2xx not 200": {http.StatusNoContent, "The proxy refused to connect to the server"},
		"a 503":         {http.StatusServiceUnavailable, "The proxy could not reach the server"},
		"a 501":         {http.StatusNotImplemented, "The proxy refused to connect to the server"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d MARKER\r\nProxy-Authenticate: Basic realm=\"MARKER\"\r\nContent-Length: 6\r\n\r\nMARKER", c.status)
			}))
			t.Cleanup(proxy.Close)
			addr := proxy.Listener.Addr().String()
			fn, err := httpclient.ProxyFunc("", "http://MARKER:MARKER@"+addr, "")
			if err != nil {
				t.Fatalf("ProxyFunc: %v", err)
			}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://h.example/MARKER", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := httpclient.New(10*time.Second, httpclient.WithProxy(fn)).Do(req)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the request through the refusing proxy succeeded")
			}
			got := errtext.Line(err)
			if got != c.want {
				t.Errorf("Line = %q, want %q", got, c.want)
			}
			_, port, _ := net.SplitHostPort(addr)
			if strings.Contains(strings.ToUpper(got), "MARKER") || strings.Contains(got, port) {
				t.Errorf("Line = %q holds the proxy's login, port or answer", got)
			}
		})
	}
}

// TestLineNamesEachProxyFailureMidTunnel sends a request through an
// httpclient-built transport to a proxy that fails after the connection is
// up, its login, address and answer text kept out of the line.
func TestLineNamesEachProxyFailureMidTunnel(t *testing.T) {
	var proxyCA []byte // set by the https row's proxy, read by its client
	cases := map[string]struct {
		proxy  func(t *testing.T) string
		client func(t *testing.T, fn func(*http.Request) (*url.URL, error)) *http.Client
		answer string
		want   string
	}{
		"an http proxy closing after CONNECT": {
			proxy:  func(t *testing.T) string { return "http://MARKER:MARKER@" + connectProxy(t, nil, "") },
			client: newClient,
			want:   "The proxy closed the connection",
		},
		"an http proxy sending a malformed answer": {
			proxy: func(t *testing.T) string {
				return "http://MARKER:MARKER@" + connectProxy(t, nil, "HTTP/1.1 200 OK\r\nMARKER-no-colon\r\n\r\n")
			},
			client: newClient,
			answer: "missing colon",
			want:   "The server's answer is not valid HTTP",
		},
		"an https proxy closing with close_notify": {
			proxy: func(t *testing.T) string {
				proxy := httptest.NewTLSServer(connectHandler(nil, ""))
				t.Cleanup(proxy.Close)
				proxyCA = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: proxy.Certificate().Raw})
				return "https://MARKER:MARKER@" + proxy.Listener.Addr().String()
			},
			client: func(t *testing.T, fn func(*http.Request) (*url.URL, error)) *http.Client {
				tr, err := httpclient.CATransport(proxyCA, httpclient.WithProxy(fn))
				if err != nil {
					t.Fatalf("CATransport: %v", err)
				}
				return &http.Client{Transport: tr}
			},
			want: "unexpected end of input",
		},
		"an http proxy stalling after CONNECT": {
			proxy: func(t *testing.T) string {
				stall := make(chan struct{})
				addr := connectProxy(t, stall, "")
				t.Cleanup(func() { close(stall) })
				return "http://MARKER:MARKER@" + addr
			},
			client: connectDeadlineClient,
			want:   "The proxy did not answer in time",
		},
		"a SOCKS5 proxy refusing the login": {
			proxy:  func(t *testing.T) string { return "socks5://MARKER:MARKER@" + socksProxy(t, 1, 0) },
			client: newClient,
			answer: "username/password",
			want:   "The proxy wants a login, or did not accept the one it got",
		},
		"a SOCKS5 proxy answering 05": {
			proxy:  func(t *testing.T) string { return "socks5://MARKER:MARKER@" + socksProxy(t, 0, 5) },
			client: newClient,
			answer: "connection refused",
			want:   "The proxy could not reach the server",
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			proxyURL := c.proxy(t)
			fn, err := httpclient.ProxyFunc("", proxyURL, "")
			if err != nil {
				t.Fatalf("ProxyFunc: %v", err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://h.example/MARKER", http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := c.client(t, fn).Do(req)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatal("the request through the failing proxy succeeded")
			}
			got := errtext.Line(err)
			if got != c.want {
				t.Errorf("Line = %q, want %q", got, c.want)
			}
			u, _ := url.Parse(proxyURL)
			if strings.Contains(strings.ToUpper(got), "MARKER") || strings.Contains(got, u.Port()) ||
				(c.answer != "" && strings.Contains(got, c.answer)) {
				t.Errorf("Line = %q holds the proxy's login, port or answer", got)
			}
		})
	}
}

func newClient(_ *testing.T, fn func(*http.Request) (*url.URL, error)) *http.Client {
	return httpclient.New(10*time.Second, httpclient.WithProxy(fn))
}

// connectDeadlineClient is a client whose connections cap a SetDeadline at
// 200ms and keep a cleared one cleared: httpclient bounds a CONNECT answer
// with SetDeadline, so its 59s bound fires in test time, and it types the
// stall over the dialer WithDialContext sets.
func connectDeadlineClient(_ *testing.T, fn func(*http.Request) (*url.URL, error)) *http.Client {
	var d net.Dialer
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := d.DialContext(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return cappedDeadlineConn{conn}, nil
	}
	return &http.Client{Transport: httpclient.Transport(httpclient.WithProxy(fn), httpclient.WithDialContext(dial))}
}

type cappedDeadlineConn struct{ net.Conn }

func (c cappedDeadlineConn) SetDeadline(t time.Time) error {
	if limit := time.Now().Add(200 * time.Millisecond); !t.IsZero() && t.After(limit) {
		t = limit
	}
	return c.Conn.SetDeadline(t)
}

// connectProxy is an http proxy serving connectHandler(stall, answer).
func connectProxy(t *testing.T, stall <-chan struct{}, answer string) string {
	proxy := httptest.NewServer(connectHandler(stall, answer))
	t.Cleanup(proxy.Close)
	return proxy.Listener.Addr().String()
}

// connectHandler takes a CONNECT, writes answer when it is not empty and
// closes the connection, after stall closes when it is not nil.
func connectHandler(stall <-chan struct{}, answer string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		if stall != nil {
			<-stall
		}
		if answer != "" {
			_, _ = io.WriteString(conn, answer)
		}
		_ = conn.Close()
	})
}

// socksProxy is a SOCKS5 proxy that asks for a login, answers it with the
// RFC 1929 status login, and answers a CONNECT with the RFC 1928 reply.
func socksProxy(t *testing.T, login, reply byte) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSOCKS(conn, login, reply)
		}
	}()
	return ln.Addr().String()
}

func serveSOCKS(conn net.Conn, login, reply byte) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	skip := func(n int) { _, _ = io.CopyN(io.Discard, r, int64(n)) }
	sized := func() {
		n, _ := r.ReadByte()
		skip(int(n))
	}
	skip(1) // VER
	sized() // METHODS
	_, _ = conn.Write([]byte{5, 2})
	skip(1) // VER
	sized() // UNAME
	sized() // PASSWD
	_, _ = conn.Write([]byte{1, login})
	if login != 0 {
		return
	}
	head := make([]byte, 4) // VER CMD RSV ATYP
	_, _ = io.ReadFull(r, head)
	switch head[3] {
	case 1:
		skip(4)
	case 3:
		sized()
	case 4:
		skip(16)
	}
	skip(2) // DST.PORT
	_, _ = conn.Write([]byte{5, reply, 0, 1, 0, 0, 0, 0, 0, 0})
}

// TestOneLineWhereverWrapped holds a caller's %w to adding nothing to Line,
// so an alert and a log of the same failure read alike.
func TestOneLineWhereverWrapped(t *testing.T) {
	marker := errors.New("MARKER")
	refused := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{Port: 1}, Err: syscall.ECONNREFUSED}
	cases := map[string]struct {
		err  error
		want string
	}{
		"an untyped error":              {marker, "an unexpected error"},
		"an untyped join":               {errors.Join(marker, nil), "an unexpected error"},
		"two untyped errors":            {errors.Join(marker, errors.New("MARKER")), "an unexpected error"},
		"two library errors":            {errors.Join(&fs.PathError{Op: "write", Path: "/MARKER", Err: syscall.ENOSPC}, context.Canceled), "could not write the file: no space left on device; canceled"},
		"a library's join":              {fmt.Errorf("%w: %w", marker, syscall.ENOSPC), "no space left on device"},
		"a library's join under a link": {&url.Error{Op: "Get", URL: "https://h/MARKER", Err: errors.Join(marker, refused)}, "Nothing answers at the server's address and port"},
		"own words in a join":           {fmt.Errorf("MARKER %w %w", errtext.New("one"), context.Canceled), "one; canceled"},
		"a wrapped errno":               {errtext.Wrap(fmt.Errorf("%w: %w", errNamed, syscall.ENOSPC), namedWords), "the named thing failed: no space left on device"},
		"own words in a Wrap's join":    {errtext.Wrap(fmt.Errorf("%w: %w", errNamed, errtext.New("own words")), namedWords), "the named thing failed; own words"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			for _, err := range []error{c.err, fmt.Errorf("MARKER: %w", c.err), fmt.Errorf("MARKER: %w", fmt.Errorf("MARKER: %w", c.err))} {
				if got := errtext.Line(err); got != c.want {
					t.Errorf("Line(%T) = %q, want %q", err, got, c.want)
				}
			}
		})
	}
}

func TestWrapKeepsTheError(t *testing.T) {
	if errtext.Wrap(nil, namedWords) != nil {
		t.Error("Wrap(nil) is not nil")
	}
	if other := errors.New("MARKER"); errtext.Wrap(other, namedWords) != other { //nolint:errorlint // Wrap returns it as it is
		t.Error("Wrap of an error namedWords does not name is not that error")
	}
	inner := fmt.Errorf("MARKER: %w", namedErrno{syscall.ENOSPC})
	err := errtext.Wrap(inner, namedWords)
	if err.Error() != inner.Error() || !errors.Is(err, errNamed) || !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("Wrap = %q, want %q matching errNamed and ENOSPC", err, inner)
	}
	if _, ok := errors.AsType[errtext.Sentence](err); ok {
		t.Error("Wrap is a Sentence")
	}
}

func TestOwnSentences(t *testing.T) {
	opened := &fs.PathError{Op: "open", Path: "/srv/MARKER", Err: syscall.ENOENT}
	sentinel := errtext.New("the folder is not served")
	err := errtext.Errorf("root %s: %w, then %v", "r1", opened, sentinel)
	if got, want := errtext.Line(err), "root r1: could not open the file: no such file or directory, then the folder is not served"; got != want {
		t.Errorf("Line(Errorf) = %q, want %q", got, want)
	}
	if got := err.Error(); strings.Contains(got, "MARKER") {
		t.Errorf("Errorf's text %q holds the path", got)
	}
	if !errors.Is(err, sentinel) || !errors.As(err, new(*fs.PathError)) {
		t.Errorf("Errorf wraps neither %v nor the path error", sentinel)
	}
	if got := errtext.Line(fmt.Errorf("MARKER: %w", sentinel)); got != "the folder is not served" {
		t.Errorf("Line(New wrapped) = %q, want the sentence", got)
	}
}

func TestLineIsOneCappedLine(t *testing.T) {
	long := &own{name: strings.Repeat("x\n", 400)}
	got := errtext.Line(long)
	if len(got) > 256 || strings.ContainsAny(got, "\r\n") || !utf8.ValidString(got) || !strings.HasPrefix(got, "own x x") {
		t.Errorf("Line = %q (%d bytes), want one valid line of at most 256 bytes", got, len(got))
	}
}

func TestText(t *testing.T) {
	t.Run("a code word", func(t *testing.T) {
		if got := errtext.Code("provider_failed").String(); got != "provider_failed" {
			t.Errorf("Code = %q, want provider_failed", got)
		}
	})
	t.Run("a word outside the code grammar", func(t *testing.T) {
		for _, w := range []string{"", "MARKER", "no space", "a-b", "https://h", strings.Repeat("a", 65)} {
			if got := errtext.Code(w); got != (errtext.Text{}) {
				t.Errorf("Code(%q) = %q, want the zero Text", w, got)
			}
		}
	})
	t.Run("an error", func(t *testing.T) {
		if got := errtext.Of(errors.New("MARKER")).String(); got != "an unexpected error" {
			t.Errorf("Of = %q, want the fallback words", got)
		}
		if got := errtext.Of(nil); got != (errtext.Text{}) {
			t.Errorf("Of(nil) = %q, want the zero Text", got)
		}
	})
	t.Run("a list", func(t *testing.T) {
		got := errtext.List(errtext.Code("no_candidate"), errtext.Text{}, errtext.Code("different_cut"))
		if got.String() != "no_candidate,different_cut" {
			t.Errorf("List = %q, want the two words", got)
		}
	})
	t.Run("a stored text", func(t *testing.T) {
		b, err := errtext.Code("sync_failed").MarshalText()
		var back errtext.Text
		if err != nil || back.UnmarshalText(b) != nil || back != errtext.Code("sync_failed") {
			t.Errorf("round trip = %q, %v; want sync_failed", back, err)
		}
		var edited errtext.Text
		_ = edited.UnmarshalText([]byte(strings.Repeat("y\n", 400)))
		if s := edited.String(); len(s) > 512 || len(s) < 500 || strings.ContainsAny(s, "\r\n") {
			t.Errorf("edited text = %q (%d bytes), want one line cut at 512 bytes", s, len(s))
		}
	})
}

// dialErr is a real dial's failure that touches no network: a deadline
// already past times it out, and a canceled ctx stops it.
func dialErr(ctx context.Context, deadline time.Time) error {
	conn, err := (&net.Dialer{Deadline: deadline}).DialContext(ctx, "tcp", "192.0.2.1:3128")
	if conn != nil {
		_ = conn.Close()
	}
	return err
}

// proxyConnect is err as net/http returns a failure to reach or set up its
// proxy: a "proxyconnect" *net.OpError inside the request's *url.Error.
func proxyConnect(err error) error {
	return &url.Error{Op: "Get", URL: "https://u:MARKER@h.example/MARKER", Err: &net.OpError{Op: "proxyconnect", Net: "tcp", Err: err}}
}

// TestDecodeNamesThePathNotTheValues: Decode words a decode failure by what was
// wrong, the JSON kinds, the declared path and the byte, so neither a value nor a
// map key the document sent shows: a map element is [*], and a key's own dots
// never become path segments.
func TestDecodeNamesThePathNotTheValues(t *testing.T) {
	type item struct {
		Tags map[string]int `json:"tags"`
		N    int            `json:"n"`
		At   time.Time      `json:"at"`
	}
	type doc struct {
		Items []item `json:"items"`
	}
	type keyed struct {
		M map[int][]int `json:"m"`
	}
	limits := jsonx.Limits{MaxDepth: 5}
	for body, c := range map[string]struct {
		into        any
		ours, plain string // by jsonx, and by encoding/json, "" where that takes it
	}{
		`{"items":[{"n":"MARKER"}]}`:                   {new(doc), "a JSON string where a number belongs in items[0].n at byte 15", "a JSON string where a number belongs at byte 23"},
		`{"items":[{"n":1.5}]}`:                        {new(doc), "a JSON number that does not fit the expected type in items[0].n at byte 15", "a JSON number that does not fit the expected type at byte 18"},
		`{"items":[{"tags":{"MARKER":"x"}}]}`:          {new(doc), "a JSON string where a number belongs in items[0].tags[*] at byte 28", "a JSON string where a number belongs at byte 31"},
		`{"items":[{"tags":{"MARKER.0[1].*.n":"x"}}]}`: {new(doc), "a JSON string where a number belongs in items[0].tags[*] at byte 37", "a JSON string where a number belongs at byte 40"},
		`{"m":{"MARKER.123":[]}}`:                      {new(keyed), "a JSON string where a number belongs in m[*] at byte 6", "a JSON number that does not fit the expected type at byte 18"},
		`{"items":{}}`:                                 {new(doc), "a JSON object where an array belongs in items at byte 9", "a JSON object where an array belongs at byte 10"},
		`{"items":[MARKER]}`:                           {new(doc), "invalid JSON in items[0] at byte 10", "invalid JSON at byte 11"},
		`{"MARKER":1,"MARKER":2}`:                      {new(doc), "a JSON object with a repeated name at byte 12", ""},
		`{"items":[{"tags":{"MARKER":[[1]]}}]}`:        {new(doc), "JSON over a decoding limit at byte 29", "a JSON array where a number belongs at byte 29"},
		`{"items":[]} MARKER`:                          {new(doc), "data after the JSON value at byte 13", "invalid JSON at byte 14"},
	} {
		t.Run(body, func(t *testing.T) {
			for _, k := range []struct {
				err  error
				want string
			}{{jsonx.Unmarshal([]byte(body), c.into, limits), c.ours}, {json.Unmarshal([]byte(body), c.into), c.plain}} {
				said, ok := errtext.Decode(k.err)
				if ok != (k.want != "") || said.String() != k.want {
					t.Errorf("Decode(%v) = %q, %v; want %q", k.err, said.String(), ok, k.want)
				}
			}
		})
	}
	for value, want := range map[string]string{
		"MARKER two": "a JSON value that does not fit the expected type", "bool": "a JSON boolean where a string belongs", "number 7": "a JSON number where a string belongs",
	} {
		if said, ok := errtext.Decode(&json.UnmarshalTypeError{Value: value, Type: reflect.TypeFor[[]byte]()}); !ok || said.String() != want {
			t.Errorf("Decode of a decoder's own %q = %q, %v; want %q", value, said.String(), ok, want)
		}
	}
	if said, ok := errtext.Decode(errors.New("MARKER")); ok {
		t.Errorf("Decode of another error = %q, want false", said.String())
	}
}
