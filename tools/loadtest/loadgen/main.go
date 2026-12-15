// Command loadgen is a tiny closed-loop HTTP load generator: N workers send requests back to back for a fixed time
// per endpoint, and it reports throughput, latency percentiles and (with -pid) the CPU time the panel process
// spent per request. It expects a panel seeded by tools/loadtest/seed.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

func token(base, id, secret string) string {
	form := url.Values{"grant_type": {"client_credentials"}, "client_id": {id}, "client_secret": {secret}}
	res, err := http.PostForm(base+"/oauth2/token", form)
	if err != nil {
		panic(err)
	}
	defer res.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
	}
	if err = json.NewDecoder(res.Body).Decode(&out); err != nil || out.AccessToken == "" {
		panic(fmt.Sprintf("token: %v %d", err, res.StatusCode))
	}
	return out.AccessToken
}

// cpuTicks returns utime+stime of a process in clock ticks (1/100 s).
func cpuTicks(pid int) int64 {
	if pid == 0 {
		return 0
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndexByte(s, ')')+2:])
	u, _ := strconv.ParseInt(f[11], 10, 64)
	st, _ := strconv.ParseInt(f[12], 10, 64)
	return u + st
}

func main() {
	base := flag.String("base", "http://127.0.0.1:8080", "")
	conc := flag.Int("c", 16, "workers")
	dur := flag.Duration("d", 10*time.Second, "duration per target")
	warm := flag.Duration("w", 2*time.Second, "warmup per target")
	label := flag.String("label", "", "")
	only := flag.String("only", "", "only run targets whose name contains this")
	pid := flag.Int("pid", 0, "panel pid, to report server CPU time per request")
	flag.Parse()

	adminTok := token(*base, "loadtest-admin", "loadtest-secret")
	userTok := token(*base, "loadtest-user", "loadtest-secret")

	//find the hashed js asset from index.html
	res, err := http.Get(*base + "/")
	if err != nil {
		panic(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	asset := ""
	for _, part := range strings.Split(string(body), "\"") {
		if strings.HasPrefix(part, "/js/") && strings.HasSuffix(part, ".js") {
			asset = part
			break
		}
	}
	if asset == "" {
		panic("no js asset in index.html")
	}

	targets := []struct{ name, path, tok string }{
		{"GET /api/servers (admin, 20/page)", "/api/servers", adminTok},
		{"GET /api/servers?limit=100 (admin)", "/api/servers?limit=100", adminTok},
		{"GET /api/servers?limit=50 (user, 40 servers)", "/api/servers?limit=50", userTok},
		{"GET /api/users (admin)", "/api/users", adminTok},
		{"GET /api/self", "/api/self", userTok},
		{"GET / (index.html)", "/", ""},
		{"GET " + asset, asset, ""},
	}
	tr := &http.Transport{MaxIdleConnsPerHost: *conc, MaxIdleConns: *conc, DisableCompression: true}
	client := &http.Client{Transport: tr, Timeout: 30 * time.Second}

	fmt.Printf("# %s c=%d d=%s\n", *label, *conc, *dur)
	fmt.Printf("| endpoint | req/s | p50 ms | p90 ms | p99 ms | server CPU µs/req | errors | bytes/resp |\n|---|---|---|---|---|---|---|---|\n")
	for _, t := range targets {
		if *only != "" && !strings.Contains(t.name, *only) {
			continue
		}
		run := func(d time.Duration) ([]time.Duration, int, int64, float64) {
			var mu sync.Mutex
			var all []time.Duration
			errs := 0
			var bytes int64
			stop := time.Now().Add(d)
			start := time.Now()
			var wg sync.WaitGroup
			for i := 0; i < *conc; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					local := make([]time.Duration, 0, 4096)
					le := 0
					var lb int64
					for time.Now().Before(stop) {
						req, _ := http.NewRequest(http.MethodGet, *base+t.path, nil)
						req.Header.Set("Accept-Encoding", "gzip, deflate, br")
						if t.tok != "" {
							req.Header.Set("Authorization", "Bearer "+t.tok)
						}
						s := time.Now()
						r, err := client.Do(req)
						if err != nil {
							le++
							continue
						}
						n, _ := io.Copy(io.Discard, r.Body)
						r.Body.Close()
						local = append(local, time.Since(s))
						lb += n
						if r.StatusCode != 200 {
							le++
						}
					}
					mu.Lock()
					all = append(all, local...)
					errs += le
					bytes += lb
					mu.Unlock()
				}()
			}
			wg.Wait()
			return all, errs, bytes, time.Since(start).Seconds()
		}
		run(*warm)
		t0 := cpuTicks(*pid)
		all, errs, bytes, secs := run(*dur)
		cpu := float64(cpuTicks(*pid)-t0) * 10000 / float64(max(len(all), 1))
		sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
		pct := func(p float64) float64 {
			if len(all) == 0 {
				return 0
			}
			return float64(all[int(float64(len(all)-1)*p)].Microseconds()) / 1000
		}
		var per int64
		if len(all) > 0 {
			per = bytes / int64(len(all))
		}
		fmt.Printf("| %s | %.0f | %.2f | %.2f | %.2f | %.0f | %d | %d |\n", t.name, float64(len(all))/secs, pct(0.5), pct(0.9), pct(0.99), cpu, errs, per)
	}
	_ = os.Stdout.Sync()
}
