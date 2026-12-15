package seed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WarmupAction is one step of the demo warm-up: it optionally starts a
// server, sends console commands and optionally stops it again.
type WarmupAction struct {
	Server   string
	Start    bool
	Commands []string
	Stop     bool
}

// WarmupPlan returns what the warm-up does after the panel came up. Console
// output only lives in the daemon's memory, so without this every server's
// console would be empty after a container start. Afterwards the demo shows
// two running servers with chat and command history, a stopped server with a
// full start/stop log and a server that crashed on its own.
func WarmupPlan() []WarmupAction {
	return []WarmupAction{
		{Server: "demo-lobby", Commands: []string{"say Welcome back to the reef!", "op Takifugu"}},
		{Server: "demo-survival", Commands: []string{"say Nightly backup finished", "tps", "save"}},
		{Server: "demo-creative", Start: true, Commands: []string{"help", "say Building contest this weekend!", "save"}, Stop: true},
		// the crashy template exits with code 1 about 18 seconds after start
		{Server: "demo-crashy", Start: true},
	}
}

// WarmupOptions configures Warmup.
type WarmupOptions struct {
	// BaseURL of the panel, e.g. http://127.0.0.1:8080
	BaseURL      string
	ClientID     string
	ClientSecret string
	// Plan defaults to WarmupPlan().
	Plan []WarmupAction
	// HTTPClient defaults to a client with a 30 second timeout.
	HTTPClient *http.Client
	// ReadyTimeout is how long to wait for the panel and for autostarted
	// servers to come up. Defaults to 2 minutes.
	ReadyTimeout time.Duration
	// Pause between start, commands and stop so the fake server has time to
	// print. Defaults to 1 second.
	Pause time.Duration
	// Logf receives progress messages. May be nil.
	Logf func(format string, args ...interface{})
}

type warmer struct {
	opts  WarmupOptions
	token string
}

// Warmup gives the demo servers some console history through the regular
// API, as a user clicking through the panel would. Failing actions are logged
// and skipped; the joined errors are returned at the end.
func Warmup(ctx context.Context, opts WarmupOptions) error {
	if opts.BaseURL == "" {
		return errors.New("warmup: base URL missing")
	}
	opts.BaseURL = strings.TrimRight(opts.BaseURL, "/")
	if opts.Plan == nil {
		opts.Plan = WarmupPlan()
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	if opts.ReadyTimeout <= 0 {
		opts.ReadyTimeout = 2 * time.Minute
	}
	if opts.Pause <= 0 {
		opts.Pause = time.Second
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...interface{}) {}
	}

	w := &warmer{opts: opts}
	if err := w.waitReady(ctx); err != nil {
		return err
	}
	if err := w.login(ctx); err != nil {
		return err
	}

	var errs []error
	for _, a := range opts.Plan {
		if err := w.run(ctx, a); err != nil {
			opts.Logf("warmup %s: %s", a.Server, err)
			errs = append(errs, fmt.Errorf("%s: %w", a.Server, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (w *warmer) waitReady(ctx context.Context) error {
	deadline := time.Now().Add(w.opts.ReadyTimeout)
	for {
		code, _, err := w.do(ctx, http.MethodGet, "/api/config", "", nil)
		if err == nil && code == http.StatusOK {
			return nil
		}
		if time.Now().After(deadline) {
			if err == nil {
				err = fmt.Errorf("status %d", code)
			}
			return fmt.Errorf("warmup: panel not ready after %s: %w", w.opts.ReadyTimeout, err)
		}
		if err := sleep(ctx, w.opts.Pause); err != nil {
			return err
		}
	}
}

func (w *warmer) login(ctx context.Context) error {
	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {w.opts.ClientID},
		"client_secret": {w.opts.ClientSecret},
	}
	code, body, err := w.do(ctx, http.MethodPost, "/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("warmup: requesting token: %w", err)
	}
	if code != http.StatusOK {
		return fmt.Errorf("warmup: requesting token: status %d", code)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err = json.Unmarshal(body, &tok); err != nil || tok.AccessToken == "" {
		return errors.New("warmup: token response has no access_token")
	}
	w.token = tok.AccessToken
	return nil
}

func (w *warmer) run(ctx context.Context, a WarmupAction) error {
	base := "/api/servers/" + url.PathEscape(a.Server)

	if a.Start {
		if err := w.expect(ctx, http.MethodPost, base+"/start?wait=true", ""); err != nil {
			return fmt.Errorf("start: %w", err)
		}
		w.opts.Logf("warmup %s: started", a.Server)
	} else if len(a.Commands) > 0 {
		// autostarted servers may still be coming up
		if err := w.waitRunning(ctx, base); err != nil {
			return err
		}
	}

	if len(a.Commands) > 0 {
		if err := sleep(ctx, w.opts.Pause); err != nil {
			return err
		}
		for _, c := range a.Commands {
			if err := w.expect(ctx, http.MethodPost, base+"/console", c); err != nil {
				return fmt.Errorf("command %q: %w", c, err)
			}
		}
		w.opts.Logf("warmup %s: sent %d commands", a.Server, len(a.Commands))
	}

	if a.Stop {
		if err := sleep(ctx, w.opts.Pause); err != nil {
			return err
		}
		if err := w.expect(ctx, http.MethodPost, base+"/stop?wait=true", ""); err != nil {
			return fmt.Errorf("stop: %w", err)
		}
		w.opts.Logf("warmup %s: stopped", a.Server)
	}
	return nil
}

func (w *warmer) waitRunning(ctx context.Context, base string) error {
	deadline := time.Now().Add(w.opts.ReadyTimeout)
	for {
		code, body, err := w.do(ctx, http.MethodGet, base+"/status", "", nil)
		if err == nil && code == http.StatusOK {
			var st struct {
				Running bool `json:"running"`
			}
			if json.Unmarshal(body, &st) == nil && st.Running {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("not running after %s", w.opts.ReadyTimeout)
		}
		if err := sleep(ctx, w.opts.Pause); err != nil {
			return err
		}
	}
}

// expect sends a request and fails unless the panel answers with 2xx.
func (w *warmer) expect(ctx context.Context, method, path, body string) error {
	var r io.Reader
	contentType := ""
	if body != "" {
		r = strings.NewReader(body)
		contentType = "text/plain"
	}
	code, _, err := w.do(ctx, method, path, contentType, r)
	if err != nil {
		return err
	}
	if code < 200 || code > 299 {
		return fmt.Errorf("status %d", code)
	}
	return nil
}

func (w *warmer) do(ctx context.Context, method, path, contentType string, body io.Reader) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, w.opts.BaseURL+path, body)
	if err != nil {
		return 0, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if w.token != "" {
		req.Header.Set("Authorization", "Bearer "+w.token)
	}
	res, err := w.opts.HTTPClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, data, err
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
