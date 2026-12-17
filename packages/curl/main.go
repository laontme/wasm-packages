// Command curl/wget for the Emmux sandbox: a small HTTP(S) client
// built as a wasip2 guest (guest networking is brokered by the host
// per-module grants). Multicall: behavior follows argv[0] basename
// ("wget" selects wget defaults). Standard library only; the CA
// bundle is embedded because sandbox guests have no /etc/ssl.
package main

import (
	"crypto/tls"
	"crypto/x509"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
)

//go:embed ca-certificates.pem
var caPEM []byte

type options struct {
	urls       []string
	output     string // -o / wget -O ("" = stdout for curl, URL basename for wget)
	remoteName bool   // curl -O
	head       bool   // -I
	includeHdrs bool   // -i
	follow     bool   // -L
	fail       bool   // -f
	silent     bool   // -s / wget -q
	showErr    bool   // -S
	verbose    bool   // -v
	insecure   bool   // -k
	maxTime    int    // seconds, 0 = none
	method     string
	data       string
	headers    []string
	outDir     string // wget -P
	quiet      bool
}

func prog() string {
	p := "curl"
	if len(os.Args) > 0 {
		p = path.Base(os.Args[0])
		p = strings.TrimSuffix(p, ".wasm")
	}
	return p
}

func usage(w io.Writer, wget bool) {
	if wget {
		fmt.Fprint(w, "Usage: wget [-q] [-O FILE] [-P DIR] URL...\n")
	} else {
		fmt.Fprint(w, "Usage: curl [options] URL...\n  -o FILE       write output to FILE\n  -O            save with remote name\n  -I            HEAD request, print headers only\n  -i            include response headers in output\n  -L            follow redirects\n  -f            fail silently (no output) on HTTP >= 400\n  -s -S -v      silent / show errors / verbose\n  -k            insecure TLS (skip certificate verification)\n  -m SECONDS    max time\n  -X METHOD     request method\n  -d DATA       POST data\n  -H HEADER     custom request header\n")
	}
}

func parse(argv []string, wget bool) (*options, error) {
	o := &options{follow: wget}
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		next := func() (string, error) {
			i++
			if i >= len(argv) {
				return "", fmt.Errorf("option %s requires an argument", a)
			}
			return argv[i], nil
		}
		switch {
		case a == "--":
			o.urls = append(o.urls, argv[i+1:]...)
			return o, nil
		case strings.HasPrefix(a, "--"):
			name := a
			switch name {
			case "--output":
				v, err := next()
				if err != nil {
					return nil, err
				}
				o.output = v
			case "--remote-name":
				o.remoteName = true
			case "--head":
				o.head = true
			case "--include":
				o.includeHdrs = true
			case "--location":
				o.follow = true
			case "--fail":
				o.fail = true
			case "--silent":
				o.silent = true
			case "--show-error":
				o.showErr = true
			case "--verbose":
				o.verbose = true
			case "--insecure":
				o.insecure = true
			case "--max-time":
				v, err := next()
				if err != nil {
					return nil, err
				}
				fmt.Sscanf(v, "%d", &o.maxTime)
			case "--request":
				v, err := next()
				if err != nil {
					return nil, err
				}
				o.method = v
			case "--data", "--data-raw", "--data-binary":
				v, err := next()
				if err != nil {
					return nil, err
				}
				o.data = v
			case "--header":
				v, err := next()
				if err != nil {
					return nil, err
				}
				o.headers = append(o.headers, v)
			case "--output-dir":
				v, err := next()
				if err != nil {
					return nil, err
				}
				o.outDir = v
			default:
				return nil, fmt.Errorf("unknown option %s", a)
			}
		case strings.HasPrefix(a, "-") && a != "-":
			// Short flags, possibly combined (booleans only combined).
			chars := a[1:]
			for j := 0; j < len(chars); j++ {
				c := chars[j]
				switch c {
				case 'o', 'O', 'P', 'm', 'X', 'd', 'H':
					var v string
					if j+1 < len(chars) {
						v = chars[j+1:]
						j = len(chars)
					} else {
						s, err := next()
						if err != nil {
							return nil, err
						}
						v = s
					}
					switch c {
					case 'o':
						o.output = v
					case 'O':
						if wget {
							o.output = v
						} else {
							o.remoteName = true
							if v != "" {
								o.output = v
							}
						}
					case 'P':
						o.outDir = v
					case 'm':
						fmt.Sscanf(v, "%d", &o.maxTime)
					case 'X':
						o.method = v
					case 'd':
						o.data = v
					case 'H':
						o.headers = append(o.headers, v)
					}
				case 'I':
					o.head = true
				case 'i':
					o.includeHdrs = true
				case 'L':
					o.follow = true
				case 'f':
					o.fail = true
				case 's':
					o.silent = true
				case 'S':
					o.showErr = true
				case 'v':
					o.verbose = true
				case 'k':
					o.insecure = true
				case 'q':
					o.quiet = true
					o.silent = true
				case 'h':
					return nil, errHelp
				default:
					return nil, fmt.Errorf("unknown option -%c", c)
				}
			}
		default:
			o.urls = append(o.urls, a)
		}
	}
	if o.method == "" {
		switch {
		case o.head:
			o.method = http.MethodHead
		case o.data != "":
			o.method = http.MethodPost
		default:
			o.method = http.MethodGet
		}
	}
	if o.silent {
		o.quiet = true
	}
	return o, nil
}

var errHelp = errors.New("help")

func caPool() *x509.CertPool {
	pool := x509.NewCertPool()
	if pool.AppendCertsFromPEM(caPEM) {
		return pool
	}
	return nil
}

func errnoFor(err error) int {
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &dnsErr):
		return 6 // couldn't resolve host
	case errors.Is(err, os.ErrDeadlineExceeded):
		return 28
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return 28
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "certificate"), strings.Contains(msg, "x509"):
		return 60
	case strings.Contains(msg, "connection refused"):
		return 7
	case strings.Contains(msg, "no such host"), strings.Contains(msg, "server misbehaving"):
		return 6
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline"):
		return 28
	}
	return 7
}

func remoteName(rawurl string) string {
	u, err := url.Parse(rawurl)
	if err != nil || u.Path == "" || strings.HasSuffix(u.Path, "/") {
		return "index.html"
	}
	return path.Base(u.Path)
}

func run(o *options, wget bool) int {
	if len(o.urls) == 0 {
		usage(os.Stderr, wget)
		return 2
	}
	pool := caPool()
	tr := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: pool, InsecureSkipVerify: o.insecure}}
	anyFail := false
	for _, raw := range o.urls {
		code := fetch(o, wget, tr, raw)
		if code != 0 {
			anyFail = true
			if !o.silent || o.showErr {
				fmt.Fprintf(os.Stderr, "%s: (%d) %s\n", prog(), code, lastErr)
			}
		}
	}
	if anyFail {
		return 1
	}
	return 0
}

var lastErr string

func fetch(o *options, wget bool, tr *http.Transport, raw string) int {
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	client := &http.Client{Transport: tr}
	if o.maxTime > 0 {
		client.Timeout = time.Duration(o.maxTime) * time.Second
	}
	redirects := 0
	if o.follow {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			redirects++
			if redirects > 10 {
				return errors.New("too many redirects")
			}
			if o.verbose {
				fmt.Fprintf(os.Stderr, "> %s %s\n", req.Method, req.URL)
			}
			return nil
		}
	} else {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}
	var body io.Reader
	if o.data != "" {
		body = strings.NewReader(o.data)
	}
	req, err := http.NewRequest(o.method, raw, body)
	if err != nil {
		lastErr = err.Error()
		return 3
	}
	req.Header.Set("User-Agent", "emmux-"+prog()+"/1.0")
	if o.data != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, h := range o.headers {
		k, v, ok := strings.Cut(h, ":")
		if ok {
			req.Header.Set(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	if o.verbose {
		fmt.Fprintf(os.Stderr, "> %s %s\n", req.Method, req.URL)
	}
	resp, err := client.Do(req)
	if err != nil {
		lastErr = unwrapErr(err)
		if strings.Contains(lastErr, "too many redirects") {
			return 47
		}
		return errnoFor(err)
	}
	defer resp.Body.Close()
	if o.verbose {
		fmt.Fprintf(os.Stderr, "< HTTP/%s %s\n", resp.Proto[strings.Index(resp.Proto, "/")+1:], resp.Status)
	}
	if o.fail && resp.StatusCode >= 400 {
		lastErr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		return 22
	}
	// Decide destination.
	dest := o.output
	toStdout := !wget && dest == "" && !o.remoteName
	name := remoteName(raw)
	if wget && dest == "" {
		dest = name
	}
	if o.remoteName && dest == "" {
		dest = name
	}
	if o.outDir != "" && dest != "" && !o.head {
		dest = path.Join(o.outDir, dest)
	}
	var out io.Writer = os.Stdout
	var f *os.File
	if !toStdout {
		if dest == "-" {
			out = os.Stdout
		} else {
			ff, err := os.Create(dest)
			if err != nil {
				lastErr = err.Error()
				return 23
			}
			f = ff
			out = ff
			defer f.Close()
			if wget && !o.quiet {
				fmt.Fprintf(os.Stderr, "Saving to: %s\n", dest)
			}
		}
	}
	if o.head || o.includeHdrs {
		var hb strings.Builder
		fmt.Fprintf(&hb, "HTTP/%s %s\r\n", resp.Proto[strings.Index(resp.Proto, "/")+1:], resp.Status)
		resp.Header.Write(&hb)
		hb.WriteString("\r\n")
		if o.head {
			fmt.Fprint(out, hb.String())
			return 0
		}
		fmt.Fprint(out, hb.String())
	}
	if o.method == http.MethodHead {
		return 0
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		lastErr = err.Error()
		return errnoFor(err)
	}
	return 0
}

func unwrapErr(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err.Error()
	}
	return err.Error()
}

func main() {
	wget := prog() == "wget"
	o, err := parse(os.Args[1:], wget)
	if err == errHelp {
		usage(os.Stdout, wget)
		os.Exit(0)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", prog(), err)
		usage(os.Stderr, wget)
		os.Exit(2)
	}
	os.Exit(run(o, wget))
}
