// Package run drives one load run: it starts the fakes and the proxy, runs
// k6 against the vendor directly and through the proxy, and keeps every
// repeat's numbers as they came. Nothing is averaged.
package run

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"hotline-load/fakes"
)

//go:embed load.js
var script []byte

var (
	errNoRequests    = errors.New("k6 summary has no http_reqs")
	errUnknownShape  = errors.New("no such call shape")
	errShapeNotWired = errors.New("the call shape is not wired into the runner yet")
	errNoK6          = errors.New("k6 is not installed (get it from https://grafana.com/docs/k6/latest/set-up/install-k6/) or not found")
	errNoAllocated   = errors.New("the proxy has not sent go.memory.allocated to the telemetry destination")
	errProxyStopped  = errors.New("the proxy stopped while starting")
	errProxyNotReady = errors.New("the proxy was not ready within 20 seconds")
	errNoProfile     = errors.New("the proxy serves no profile pages: it needs --profile-address, which an older build lacks")
	errNoMoreSpecs   = errors.New("no more specs")
	errBadInterval   = errors.New("bad metric interval")
	errBadOutage     = errors.New("bad outage")
	errProcStat      = errors.New("cannot read the proxy's processor time from /proc or ps")
	errPSTime        = errors.New("not a time from ps")
)

// Config is what a run needs.
type Config struct {
	// Proxy is the built hotline-proxy program; Spec the spec it checks
	// calls against: SSM's, or S3's for the xml shape.
	Proxy string
	Spec  string
	// K6 is the k6 program; empty means the one on the path.
	K6 string
	// OutDir holds one folder per run.
	OutDir string
	// Shape names the call shape: small-json, medium-json, large-json,
	// huge-json, slow or xml; or a WebSocket one: live-plain, live-alone,
	// live-context, kraken-plain, kraken-alone or kraken-context.
	Shape string
	// Rate is calls a second; Duration is how long each repeat lasts, as k6
	// writes it ("20s").
	Rate     int
	Duration string
	// Repeats is how many times direct and proxy are each run, alternating.
	Repeats int
	// Settle is the wait before and after each proxy run for the proxy's
	// memory number; zero means DefaultSettle.
	Settle time.Duration
	// MetricInterval is how often the proxy sends its own numbers, as the
	// proxy's metricInterval writes it ("1s"); empty means DefaultMetricInterval.
	// Within a window the proxy keeps the latest value of a gauge and the
	// total of a counter, so a long interval sends fewer points. It needs a
	// proxy that serves its memory exactly (--profile-address, which the runner gives).
	MetricInterval string
	// MoreSpecs is a folder of specs (one folder each, as in specs/aws) that
	// the proxy loads as well, besides Spec. Calls still go to Spec's api; the
	// others only show what a proxy that knows many apis costs in memory.
	MoreSpecs string
	// Profile adds one more proxy run after the repeats, not counted in the
	// numbers, that saves a processor and a memory profile into the run
	// folder. The proxy needs --profile-address, which the runner gives.
	Profile bool
	// ProxyCPUs names the processor cores the proxy runs on, as taskset writes
	// them ("0,1"); empty means any. With the rest of the load test (k6, the
	// fake vendor and receiver) kept on the other cores, the proxy no longer
	// shares a core with them, so a drop shows the proxy's own limit.
	ProxyCPUs string
	// Sessions is how many WebSocket sessions a live shape keeps open at
	// once; Rate is not used for those.
	Sessions int
	// Label names what is measured (for example the branch), kept in every
	// result so runs of two builds can be set side by side.
	Label string
	// DiskQueue gives the proxy's exporter a disk queue, in a fresh folder
	// of each run, so what does not fit in memory goes to disk (Peter,
	// 2026-11-27). A proxy older than the disk queue refuses the setting.
	DiskQueue bool
	// Outage, when set, has the fake receiver answer records and spans
	// with 503 for this long in the middle of each proxy repeat, as a
	// collector in a short outage does; it needs DiskQueue. The repeat then
	// waits until the proxy has sent everything it held.
	Outage time.Duration
	// Out is where the table goes; nil means nowhere.
	Out io.Writer
}

// Latency is what k6 says about one target in one repeat: how many calls,
// how many failed, and the delay in milliseconds at the middle call (p50)
// and the calls slower than 95 and 99 out of 100.
type Latency struct {
	Calls  int     `json:"calls"`
	Failed int     `json:"failed"`
	P50    float64 `json:"p50Ms"`
	P95    float64 `json:"p95Ms"`
	P99    float64 `json:"p99Ms"`
}

// Result is one repeat, kept as it came.
type Result struct {
	Label    string  `json:"label,omitempty"`
	Shape    string  `json:"shape"`
	Rate     int     `json:"ratePerSecond"`
	Duration string  `json:"duration"`
	Repeat   int     `json:"repeat"`
	Direct   Latency `json:"direct"`
	Proxy    Latency `json:"proxy"`
	// ExtraP50, ExtraP95 and ExtraP99 are the proxy's delay minus the direct
	// delay, in milliseconds.
	ExtraP50 float64 `json:"extraP50Ms"`
	ExtraP95 float64 `json:"extraP95Ms"`
	ExtraP99 float64 `json:"extraP99Ms"`
	// CPUMicrosPerCall is the processor time the proxy process used during
	// the proxy run (from /proc, or ps on a Mac), divided by the calls made, in microseconds.
	CPUMicrosPerCall float64 `json:"proxyCpuMicrosPerCall"`
	// AllocatedBytesPerCall is the growth of the proxy's go.memory.allocated
	// during the run and the 16 seconds after, divided by the calls made.
	AllocatedBytesPerCall float64 `json:"proxyAllocatedBytesPerCall"`
	// PeakRSSKB is the highest resident memory of the proxy process sampled
	// once a second during the proxy run, in kilobytes.
	PeakRSSKB int `json:"proxyPeakRssKb"`
	// OTLPRequests and OTLPBytes are what the receiver got during the proxy
	// run and the wait after it.
	OTLPRequests int64 `json:"otlpRequests"`
	OTLPBytes    int64 `json:"otlpBytes"`
	// The same, for the sends of records (/v1/logs) and of spans
	// (/v1/traces) alone. The rest are the proxy's metrics.
	OTLPRecordRequests int64 `json:"otlpRecordRequests"`
	OTLPRecordBytes    int64 `json:"otlpRecordBytes"`
	OTLPSpanRequests   int64 `json:"otlpSpanRequests"`
	OTLPSpanBytes      int64 `json:"otlpSpanBytes"`
	// RecordsDropped and SpansDropped are what the proxy's exporters lost
	// during the run, by their own count.
	RecordsDropped int64 `json:"recordsDropped"`
	SpansDropped   int64 `json:"spansDropped"`
	// DiskPeakBytes is the most bytes the disk queue's files took at once,
	// and LongestWaitSeconds the longest an item waited in the queue, in
	// memory or on disk, as the proxy's own numbers said.
	DiskPeakBytes      int64   `json:"diskPeakBytes,omitempty"`
	LongestWaitSeconds float64 `json:"longestWaitSeconds,omitempty"`
	// DrainSeconds is, after an outage, how long the proxy took from the
	// collector's return until nothing waited.
	DrainSeconds float64 `json:"drainSeconds,omitempty"`
}

// ReadSummary takes the numbers out of a k6 summary file.
func ReadSummary(raw []byte) (Latency, error) {
	var s struct {
		Metrics map[string]map[string]float64 `json:"metrics"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return Latency{}, fmt.Errorf("k6 summary is not JSON: %w", err)
	}
	reqs, ok := s.Metrics["http_reqs"]
	if !ok {
		return Latency{}, errNoRequests
	}
	d := s.Metrics["http_req_duration"]
	l := Latency{Calls: int(reqs["count"]), P50: d["med"], P95: d["p(95)"], P99: d["p(99)"]}
	if f, ok := s.Metrics["http_req_failed"]; ok {
		l.Failed = int(f["passes"])
	}
	return l, nil
}

// NextRunDir makes the next folder, run-001, run-002 and so on, so no run
// ever overwrites another.
func NextRunDir(out string) (string, error) {
	if err := os.MkdirAll(out, 0o750); err != nil {
		return "", err
	}
	for n := 1; ; n++ {
		dir := filepath.Join(out, fmt.Sprintf("run-%03d", n))
		err := os.Mkdir(dir, 0o750)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
}

// call is what k6 sends for a shape: the API the proxy knows it as, the
// method, what follows the vendor's address (the path and query), the
// service the request is signed for, and for SSM the action and body. name
// is how the scenario line names the call. For a multipart upload, k6
// builds the body itself from fileBytes and promptBytes, as a body that
// large can't go in an environment variable.
type call struct {
	api, method, path, service, action, body, name string
	fileBytes, promptBytes                         int
}

func callFor(shape string) (call, error) {
	if _, ok := fakes.Shapes()[shape]; !ok {
		return call{}, fmt.Errorf("%w: no call shape called %q", errUnknownShape, shape)
	}
	ssm := func(action, body string) call {
		return call{api: "ssm", method: http.MethodPost, service: "ssm", action: action, body: body, name: action}
	}
	switch shape {
	case "medium-json", "large-json", "huge-json":
		return ssm("AmazonSSM.GetParametersByPath", `{"Path":"/shop"}`), nil
	case "small-json", "slow":
		return ssm("AmazonSSM.GetParameter", `{"Name":"/shop/db-url","WithDecryption":true}`), nil
	case "xml":
		return call{api: "s3", method: http.MethodGet, path: "?list-type=2&prefix=invoice-", service: "s3", name: "S3 ListObjectsV2"}, nil
	case "multipart", "multipart-long-prompt":
		upload := call{
			api: "openai", method: http.MethodPost, path: "v1/audio/transcriptions", service: "openai",
			fileBytes: 300 << 10, name: "OpenAI transcription, a 300 KiB audio file",
		}
		if shape == "multipart-long-prompt" {
			upload.promptBytes = 1 << 20
			upload.name += " and a 1 MiB prompt"
		}
		return upload, nil
	case "stream-sse":
		return call{
			api: "anthropic", method: http.MethodPost, path: "v1/messages", service: "anthropic",
			body: `{"model":"claude-opus-5-5","max_tokens":256,"stream":true,"messages":[{"role":"user","content":"Hi"}]}`,
			name: fmt.Sprintf("Anthropic messages, streamed in %d events", len(fakes.Shapes()[shape].Events)),
		}, nil
	}
	return call{}, fmt.Errorf("%w: %q", errShapeNotWired, shape)
}

// Scenario says in one line what a run does: the call, the size of the
// response, the rate, how long each repeat lasts and how many there are.
func Scenario(cfg Config) (string, error) {
	c, err := callFor(cfg.Shape)
	if err != nil {
		return "", err
	}
	size := len(fakes.Shapes()[cfg.Shape].Body)
	response := fmt.Sprintf("%d bytes", (size+50)/100*100)
	if size >= 1000 {
		response = fmt.Sprintf("%d KB", size/1000)
	}
	repeats := fmt.Sprintf("%d repeats", cfg.Repeats)
	if cfg.Repeats == 1 {
		repeats = "1 repeat"
	}
	return fmt.Sprintf("scenario: %s (%s, response about %s), %d calls a second for %s, %s, each direct then through the proxy",
		cfg.Shape, c.name, response, cfg.Rate, cfg.Duration, repeats), nil
}

// Run does the whole run and returns its folder.
func Run(cfg Config) (string, error) {
	if _, live := liveShape(cfg.Shape); live {
		return RunLive(cfg)
	}
	c, err := callFor(cfg.Shape)
	if err != nil {
		return "", err
	}
	if err := CheckOutage(cfg); err != nil {
		return "", err
	}
	if line, err := Scenario(cfg); err == nil && cfg.Out != nil {
		_, _ = fmt.Fprintln(cfg.Out, line)
	}
	k6 := cfg.K6
	if k6 == "" {
		k6 = "k6"
	}
	k6Path, err := exec.LookPath(k6)
	if err != nil {
		return "", fmt.Errorf("%w at %s", errNoK6, k6)
	}
	dir, err := NextRunDir(cfg.OutDir)
	if err != nil {
		return "", err
	}
	vendor, err := fakes.StartVendor(fakes.Shapes()[cfg.Shape])
	if err != nil {
		return "", err
	}
	defer vendor.Close()
	receiver, err := fakes.StartReceiver()
	if err != nil {
		return "", err
	}
	defer receiver.Close()

	work, err := os.MkdirTemp("", "hotline-load-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(work) }()
	tags := PushTags{Shape: cfg.Shape, Rate: cfg.Rate, Label: cfg.Label}
	resource := ""
	if forward := ForwardFromEnv(os.Getenv); forward != nil {
		receiver.Forward(forward)
		resource = TelemetryResource(tags)
	}
	p, err := startProxy(cfg, c.api, work, vendor.CertPEM, receiver, resource)
	if err != nil {
		return "", err
	}
	defer KeepProxyLog(work, dir) // after the proxy has stopped, before the folder goes
	defer p.stop()

	scriptPath := filepath.Join(work, "load.js")
	if err := os.WriteFile(scriptPath, script, 0o600); err != nil {
		return "", err
	}
	_, vendorPort, _ := net.SplitHostPort(vendor.TLSAddr)
	d := driver{k6: k6Path, script: scriptPath, call: c, rate: cfg.Rate, settle: cfg.Settle, tags: tags, outage: cfg.Outage}
	if d.settle == 0 {
		d.settle = DefaultSettle
	}
	_, probe := TotalAllocated(p.profileAddr)
	d.exact = probe == nil
	if err := CheckMetricInterval(cfg.metricInterval(), d.exact); err != nil {
		return "", err
	}
	d.directURL = "http://" + vendor.PlainAddr + "/"
	d.proxyURL = "http://" + p.addr + "/https://localhost:" + vendorPort + "/"
	// A short warm-up, so connections and caches are not part of the numbers.
	if _, err := d.k6run(filepath.Join(work, "warmup.json"), "3s", d.proxyURL, true, 100, "warmup", 0); err != nil {
		return "", fmt.Errorf("warm-up through the proxy failed: %w", err)
	}

	var results []Result
	for n := 1; n <= cfg.Repeats; n++ {
		repeat := filepath.Join(dir, fmt.Sprintf("repeat-%d", n))
		if err := os.Mkdir(repeat, 0o750); err != nil {
			return "", err
		}
		direct, err := d.k6run(filepath.Join(repeat, "direct-summary.json"), cfg.Duration, d.directURL, false, cfg.Rate, "measured", n)
		if err != nil {
			return "", fmt.Errorf("direct run %d: %w", n, err)
		}
		r, err := d.measured(p, receiver, filepath.Join(repeat, "proxy-summary.json"), cfg.Duration, n)
		if err != nil {
			return "", fmt.Errorf("proxy run %d: %w", n, err)
		}
		r.Label, r.Shape, r.Rate, r.Duration, r.Repeat, r.Direct = cfg.Label, cfg.Shape, cfg.Rate, cfg.Duration, n, direct
		r.ExtraP50, r.ExtraP95, r.ExtraP99 = r.Proxy.P50-direct.P50, r.Proxy.P95-direct.P95, r.Proxy.P99-direct.P99
		raw, err := json.MarshalIndent(r, "", "  ") //nolint:errchkjson // plain numbers and text; a NaN would only come from zero calls
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(repeat, "result.json"), raw, 0o600); err != nil {
			return "", err
		}
		results = append(results, r)
	}
	if cfg.Out != nil {
		table(cfg.Out, results)
		if cfg.DiskQueue {
			queueTable(cfg.Out, results)
		}
		if n := receiver.ForwardFailures(); n > 0 {
			fmt.Fprintf(cfg.Out, "warning: %d sends of the proxy's own numbers to Grafana failed, the last: %s\n", n, receiver.ForwardError())
		}
	}
	if cfg.Profile {
		load := func(summary string) error {
			_, err := d.k6run(summary, cfg.Duration, d.proxyURL, true, d.rate, "profile", 0)
			return err
		}
		if err := saveProfiles(cfg, p, filepath.Join(dir, "profile"), tags, load); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// saveProfiles runs the proxy once more under load, not counted in the
// numbers, saves its profiles into folder and sends them to Pyroscope when
// it is set. load runs k6 through the proxy for that run.
func saveProfiles(cfg Config, p *proxyProcess, folder string, tags PushTags, load func(summary string) error) error {
	began := time.Now()
	if err := profileRun(p, folder, cfg.Duration, load); err != nil {
		return fmt.Errorf("profile run: %w", err)
	}
	if pyroscope := PyroscopeFromEnv(os.Getenv); pyroscope != nil {
		// A failed upload is a warning: the files are in the artifact.
		for _, name := range []string{"cpu.pprof", "allocs.pprof"} {
			if err := pyroscope.Upload(filepath.Join(folder, name), PyroscopeName(tags), began, time.Now()); err != nil && cfg.Out != nil {
				_, _ = fmt.Fprintf(cfg.Out, "warning: sending %s to Pyroscope failed: %v\n", name, err)
			}
		}
	}
	return nil
}

// profileRun runs load once more and saves a processor profile of the
// middle of the run and the memory profile after it.
func profileRun(p *proxyProcess, folder, duration string, load func(summary string) error) error {
	if err := os.Mkdir(folder, 0o750); err != nil {
		return err
	}
	length, err := time.ParseDuration(duration)
	if err != nil {
		return err
	}
	seconds := max(1, int(length.Seconds())-4)
	cpu, mutex := make(chan error, 1), make(chan error, 1)
	go func() {
		time.Sleep(2 * time.Second)
		cpu <- FetchProfile(fmt.Sprintf("http://%s/debug/pprof/profile?seconds=%d", p.profileAddr, seconds), filepath.Join(folder, "cpu.pprof"))
	}()
	// The waits on locks over the same span: with seconds, the page gives
	// only what changed in it, not every wait since the proxy started.
	go func() {
		time.Sleep(2 * time.Second)
		mutex <- FetchProfile(fmt.Sprintf("http://%s/debug/pprof/mutex?seconds=%d", p.profileAddr, seconds), filepath.Join(folder, "mutex.pprof"))
	}()
	if err := load(filepath.Join(folder, "proxy-summary.json")); err != nil {
		return err
	}
	if err := errors.Join(<-cpu, <-mutex); err != nil {
		return err
	}
	return FetchProfile("http://"+p.profileAddr+"/debug/pprof/allocs", filepath.Join(folder, "allocs.pprof"))
}

// TotalAllocated is the proxy's total bytes handed out so far, read from the
// page a proxy started with --profile-address serves at addr. It is exact at
// once, unlike the telemetry number that lags up to 15 seconds.
func TotalAllocated(addr string) (uint64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/debug/vars", http.NoBody)
	if err != nil {
		return 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%w (%s answered %s)", errNoProfile, addr, resp.Status)
	}
	var vars struct {
		Memstats struct {
			TotalAlloc uint64
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&vars); err != nil {
		return 0, fmt.Errorf("%s/debug/vars is not JSON: %w", addr, err)
	}
	return vars.Memstats.TotalAlloc, nil
}

// FetchProfile saves what a profiling page answers into a file.
func FetchProfile(url, file string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w (%s answered %s)", errNoProfile, url, resp.Status)
	}
	out, err := os.Create(file) //nolint:gosec // a file in the run folder
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, resp.Body); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// table prints one line per repeat.
func table(w io.Writer, results []Result) {
	_, _ = fmt.Fprintln(w, "repeat  calls  failed  extra p50 / p95 / p99 (ms)   cpu us/call  allocated KB/call  peak memory MB")
	for _, r := range results {
		_, _ = fmt.Fprintf(w, "%6d  %5d  %6d  %8.2f / %6.2f / %6.2f   %11.0f  %17.1f  %14d\n",
			r.Repeat, r.Proxy.Calls, r.Proxy.Failed+r.Direct.Failed, r.ExtraP50, r.ExtraP95, r.ExtraP99,
			r.CPUMicrosPerCall, r.AllocatedBytesPerCall/1024, r.PeakRSSKB/1024)
	}
}

// queueTable prints, per repeat, what the proxy's queue held: what it
// lost, the most its disk queue took, the longest an item waited, and
// after an outage how long it took to send it all.
func queueTable(w io.Writer, results []Result) {
	_, _ = fmt.Fprintln(w, "repeat  records lost  spans lost  disk peak MB  longest wait s  drain s")
	for _, r := range results {
		_, _ = fmt.Fprintf(w, "%6d  %12d  %10d  %12.1f  %14.1f  %7.1f\n",
			r.Repeat, r.RecordsDropped, r.SpansDropped, float64(r.DiskPeakBytes)/(1<<20), r.LongestWaitSeconds, r.DrainSeconds)
	}
}

// driver runs k6 for one call shape.
type driver struct {
	k6, script          string
	call                call
	rate                int
	settle              time.Duration
	tags                PushTags
	directURL, proxyURL string
	// exact says the proxy serves its own memory number, so no waiting.
	exact bool
	// outage is how long the receiver is busy in each proxy repeat.
	outage time.Duration
}

func (d driver) k6run(summary, duration, url string, viaProxy bool, rate int, phase string, repeat int) (Latency, error) {
	auth, target := "0", "direct"
	if viaProxy {
		auth, target = "1", "proxy"
	}
	args := []string{"run", "-q", "--summary-export=" + summary}
	args = append(args, PushOptions(os.Getenv("K6_PROMETHEUS_RW_SERVER_URL"), d.tags, target, phase, repeat)...)
	args = append(args, d.script)
	cmd := exec.CommandContext(context.Background(), d.k6, args...) //nolint:gosec // the k6 the person chose
	cmd.Env = append(os.Environ(), "URL="+url+d.call.path, "METHOD="+d.call.method, "SERVICE="+d.call.service,
		"BODY="+d.call.body, "ACTION="+d.call.action, "AUTH="+auth,
		"FILE_BYTES="+strconv.Itoa(d.call.fileBytes), "PROMPT_BYTES="+strconv.Itoa(d.call.promptBytes),
		"RATE="+strconv.Itoa(rate), "DURATION="+duration)
	if out, err := cmd.CombinedOutput(); err != nil {
		return Latency{}, fmt.Errorf("k6 failed: %w: %s", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(summary) //nolint:gosec // the file k6 just wrote
	if err != nil {
		return Latency{}, err
	}
	return ReadSummary(raw)
}

// PushTags says which call shape the numbers sent to Grafana belong to.
type PushTags struct {
	Shape, Label string
	Rate         int
}

// PushOptions are the extra k6 options that send k6's own numbers to Grafana
// by Prometheus remote write. With no push address there are none, so local
// runs behave as before. The url tag is left out: the proxy's port changes on
// every run, and each new url would make a new series.
func PushOptions(pushURL string, t PushTags, target, phase string, repeat int) []string {
	if pushURL == "" {
		return nil
	}
	opts := []string{
		"-o", "experimental-prometheus-rw",
		"--system-tags=method,status,name,scenario,expected_response",
		"--tag", "shape=" + t.Shape, "--tag", "rate=" + strconv.Itoa(t.Rate),
		"--tag", "target=" + target,
	}
	// k6 refuses a tag with an empty value, and a run without a label has none.
	if t.Label != "" {
		opts = append(opts, "--tag", "label="+t.Label)
	}
	return append(opts, "--tag", "repeat="+strconv.Itoa(repeat), "--tag", "phase="+phase)
}

// CheckOutage refuses an outage without a disk queue, and one that does
// not fit inside a repeat.
func CheckOutage(cfg Config) error {
	if cfg.Outage <= 0 {
		return nil
	}
	if !cfg.DiskQueue {
		return fmt.Errorf("%w: an outage needs -disk-queue", errBadOutage)
	}
	length, err := time.ParseDuration(cfg.Duration)
	if err != nil || cfg.Outage >= length {
		return fmt.Errorf("%w: an outage of %s does not fit in repeats of %s", errBadOutage, cfg.Outage, cfg.Duration)
	}
	return nil
}

// DiskQueueYAML is the exporter's disk queue settings, in a folder of the
// run's own, or nothing without one.
func DiskQueueYAML(on bool, work string) string {
	if !on {
		return ""
	}
	return fmt.Sprintf("      queueFolder: %q\n      queueDisk: 1GiB\n", filepath.Join(work, "queue"))
}

func (c Config) metricInterval() string {
	if c.MetricInterval == "" {
		return DefaultMetricInterval
	}
	return c.MetricInterval
}

// ProxyCommand is the program and arguments that start the proxy: as it is,
// or, with cores named, under taskset (Linux), which starts the proxy itself
// in the same process, so its processor time and memory are still read from
// the same process number.
func ProxyCommand(cpus, proxy string, args []string) (string, []string) {
	if cpus == "" {
		return proxy, args
	}
	return "taskset", append([]string{"-c", cpus, proxy}, args...)
}

// ForwardFromEnv says where the proxy's own numbers go on to, from
// GRAFANA_OTLP_ENDPOINT (Grafana Cloud's OpenTelemetry address, ending in
// /otlp), GRAFANA_OTLP_USERNAME (the instance id) and GRAFANA_OTLP_PASSWORD
// (a token that may write metrics). Without the address and the instance id
// it is nil, and nothing is sent.
func ForwardFromEnv(getenv func(string) string) *fakes.Forward {
	url, user := getenv("GRAFANA_OTLP_ENDPOINT"), getenv("GRAFANA_OTLP_USERNAME")
	if url == "" || user == "" {
		return nil
	}
	return &fakes.Forward{URL: url, Username: user, Password: getenv("GRAFANA_OTLP_PASSWORD")}
}

// TelemetryResource is the resource section of the proxy's telemetry setting
// (two levels in), naming the run, so its numbers can be told apart in Grafana.
func TelemetryResource(t PushTags) string {
	var b strings.Builder
	b.WriteString("    resource:\n")
	fmt.Fprintf(&b, "      service.name: %q\n", "hotline-proxy-load")
	// One load test runs at a time, so the instance names only the shape, rate
	// and label; runs are told apart by time.
	instance := fmt.Sprintf("%s-%d", t.Shape, t.Rate)
	if t.Label != "" {
		instance += "-" + t.Label
	}
	fmt.Fprintf(&b, "      service.instance.id: %q\n", instance)
	fmt.Fprintf(&b, "      hotline.load.shape: %q\n", t.Shape)
	fmt.Fprintf(&b, "      hotline.load.rate: %q\n", strconv.Itoa(t.Rate))
	if t.Label != "" {
		fmt.Fprintf(&b, "      hotline.load.label: %q\n", t.Label)
	}
	return b.String()
}

// prefixWriter puts a prefix in front of each complete line it is given.
type prefixWriter struct {
	mu     sync.Mutex
	out    io.Writer
	prefix string
	part   []byte
}

// NewPrefixWriter makes a writer that passes each complete line on to out
// with prefix in front, so the proxy's log lines show in the job log as they
// happen, apart from k6's. A line that is not finished waits for its end.
func NewPrefixWriter(out io.Writer, prefix string) io.Writer {
	return &prefixWriter{out: out, prefix: prefix}
}

func (w *prefixWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.part = append(w.part, p...)
	for {
		i := bytes.IndexByte(w.part, '\n')
		if i < 0 {
			break
		}
		// A failing console is no reason to stop the proxy.
		_, _ = io.WriteString(w.out, w.prefix+string(w.part[:i+1]))
		w.part = w.part[i+1:]
	}
	return len(p), nil
}

// ProxyArgs are the arguments the proxy is started with. The log level is
// info, so what the proxy says about itself (starting, stopping, warnings)
// shows in the job log, a line at a time.
func ProxyArgs(conf, cert, profileAddr string) []string {
	args := []string{"run", "--config", conf, "--trust-file", cert, "--log-level", "info", "--drain-delay", "0s"}
	if profileAddr == "" {
		return args
	}
	return append(args, "--profile-address", profileAddr)
}

// pagesAt is where a proxy serves its profile pages: at the address given
// with --profile-address, or on the admin port of a build from before it.
func pagesAt(profileAddr, adminAddr string) string {
	if profileAddr != "" {
		return profileAddr
	}
	return adminAddr
}

// RetiredPprofYAML is the line of the telemetry section that turns on the
// profile pages of a build from before --profile-address, on its admin port:
// none for a build that takes the option, which only warns about it.
func RetiredPprofYAML(offersProfileAddress bool) string {
	if offersProfileAddress {
		return ""
	}
	return "  pprof: true\n"
}

// OffersProfileAddress says whether a built proxy takes --profile-address,
// from the options its run command lists. A build from before 2026-12-29
// does not, and would not start with it: make load-compare may measure one.
func OffersProfileAddress(proxy string) bool {
	// A build that cannot be asked offers nothing, and fails later with why.
	help, _ := exec.CommandContext(context.Background(), proxy, "run", "-h").CombinedOutput()
	return strings.Contains(string(help), "-profile-address")
}

// OffersAdminAddress says whether a built proxy takes --admin-address,
// which replaced the config's admin section on 2026-12-30.
func OffersAdminAddress(proxy string) bool {
	// A build that cannot be asked offers nothing, and fails later with why.
	help, _ := exec.CommandContext(context.Background(), proxy, "run", "-h").CombinedOutput()
	return strings.Contains(string(help), "-admin-address")
}

// KeepProxyLog copies the proxy's log (proxy.log in work) into the run
// folder, so it is kept with the results.
func KeepProxyLog(work, dir string) {
	raw, err := os.ReadFile(filepath.Join(work, "proxy.log")) //nolint:gosec // in our own temporary folder
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "proxy.log"), raw, 0o600)
}

// DefaultMetricInterval is how often the proxy sends its own numbers, unless
// told otherwise: fast, because the runner reads the proxy's memory from them
// when the proxy does not serve it exactly.
const DefaultMetricInterval = "1s"

// CheckMetricInterval refuses an interval that is no duration, and one
// longer than a second for a proxy that does not serve its memory exactly,
// whose memory the runner has to read from the numbers it sends.
func CheckMetricInterval(interval string, exact bool) error {
	d, err := time.ParseDuration(interval)
	if err != nil {
		return fmt.Errorf("%w: %q is not a duration", errBadInterval, interval)
	}
	if !exact && d > time.Second {
		return fmt.Errorf("%w: a metric interval of %s needs a proxy started with --profile-address, which serves its memory exactly; without it the interval must be 1s", errBadInterval, interval)
	}
	return nil
}

// DefaultSettle is how long to wait before and after each proxy run for the
// proxy's memory number. The proxy sends its telemetry every second, but the
// OpenTelemetry Go runtime library re-reads Go's counters at most every 15
// seconds, so a shorter wait can read a stale value and lose part of the
// memory handed out (the cause of the 90, 35 and 45 KB per call that the same
// load showed in three repeats).
const DefaultSettle = 16 * time.Second

// measured runs k6 through the proxy and reads the proxy's own cost.
func (d driver) measured(p *proxyProcess, receiver *fakes.Receiver, summary, duration string, repeat int) (Result, error) {
	allocated := func() (uint64, bool) {
		if d.exact {
			n, err := TotalAllocated(p.profileAddr)
			return n, err == nil
		}
		n, ok := receiver.Allocated()
		return uint64(n), ok //nolint:gosec // a byte count, never negative
	}
	if !d.exact {
		time.Sleep(d.settle)
	}
	receiver.ResetQueueing()
	recordsLost0, spansLost0 := receiver.Dropped()
	alloc0, ok := allocated()
	if !ok {
		return Result{}, errNoAllocated
	}
	reqs0, bytes0 := receiver.Requests(), receiver.Bytes()
	records0, spans0 := receiver.Records(), receiver.Spans()
	cpu0, err := p.cpuTicks()
	if err != nil {
		return Result{}, err
	}
	sampler := p.sampleMemory()
	back := d.startOutage(receiver, duration)
	l, err := d.k6run(summary, duration, d.proxyURL, true, d.rate, "measured", repeat)
	drain := 0.0
	if d.outage > 0 {
		drain = SecondsToDrain(<-back, receiver, drainLimit)
	}
	peak := sampler()
	if err != nil {
		return Result{}, err
	}
	cpu1, err := p.cpuTicks()
	if err != nil {
		return Result{}, err
	}
	if !d.exact {
		time.Sleep(d.settle)
	}
	alloc1, _ := allocated()
	calls := float64(l.Calls)
	records, spans := receiver.Records(), receiver.Spans()
	recordsLost1, spansLost1 := receiver.Dropped()
	diskPeak, longest, _ := receiver.QueueNumbers()
	return Result{
		Proxy:                 l,
		CPUMicrosPerCall:      float64(cpu1-cpu0) * 10000 / calls, // 100 ticks a second
		AllocatedBytesPerCall: float64(alloc1-alloc0) / calls,
		PeakRSSKB:             peak,
		OTLPRequests:          receiver.Requests() - reqs0,
		OTLPBytes:             receiver.Bytes() - bytes0,
		OTLPRecordRequests:    records.Requests - records0.Requests,
		OTLPRecordBytes:       records.Bytes - records0.Bytes,
		OTLPSpanRequests:      spans.Requests - spans0.Requests,
		OTLPSpanBytes:         spans.Bytes - spans0.Bytes,
		RecordsDropped:        recordsLost1 - recordsLost0,
		SpansDropped:          spansLost1 - spansLost0,
		DiskPeakBytes:         diskPeak,
		LongestWaitSeconds:    longest,
		DrainSeconds:          drain,
	}, nil
}

// drainLimit is the longest a repeat waits after an outage for the proxy
// to send what it held.
const drainLimit = 5 * time.Minute

// startOutage has the receiver answer 503 for the outage, in the middle
// of a repeat that lasts duration, and gives the time it ended on the
// channel; with no outage nothing happens.
func (d driver) startOutage(receiver *fakes.Receiver, duration string) <-chan time.Time {
	back := make(chan time.Time, 1)
	if d.outage <= 0 {
		return back
	}
	// Run checked the duration before any repeat.
	length, _ := time.ParseDuration(duration)
	go func() {
		time.Sleep((length - d.outage) / 2)
		receiver.SetBusy(true)
		time.Sleep(d.outage)
		receiver.SetBusy(false)
		back <- time.Now()
	}()
	return back
}

// SecondsToDrain waits, up to limit, until the proxy's own numbers say nothing
// waits in its queues, and gives the seconds since back, when the
// collector returned; the limit when it never drained.
func SecondsToDrain(back time.Time, receiver *fakes.Receiver, limit time.Duration) float64 {
	for deadline := back.Add(limit); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		if _, _, waiting := receiver.QueueNumbers(); waiting == 0 && time.Since(back) > time.Second {
			return time.Since(back).Seconds()
		}
	}
	return limit.Seconds()
}

// proxyProcess is the running proxy.
type proxyProcess struct {
	cmd  *exec.Cmd
	addr string
	// profileAddr is where the proxy serves profiles: at --profile-address,
	// or on the admin port for a build from before it.
	profileAddr string
}

func freeAddr() (string, error) {
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String(), nil
}

// startProxy writes the proxy's config, starts it and waits until it is
// ready for calls.
func startProxy(cfg Config, api, work string, vendorCert []byte, receiver *fakes.Receiver, resource string) (*proxyProcess, error) {
	proxyAddr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	adminAddr, err := freeAddr()
	if err != nil {
		return nil, err
	}
	profileAddr := ""
	if OffersProfileAddress(cfg.Proxy) {
		if profileAddr, err = freeAddr(); err != nil {
			return nil, err
		}
	}
	cert := filepath.Join(work, "vendor.pem")
	conf := filepath.Join(work, "hotline-proxy.yaml")
	spec, err := filepath.Abs(cfg.Spec)
	if err != nil {
		return nil, err
	}
	var more []MoreAPI
	if cfg.MoreSpecs != "" {
		if more, err = MoreAPIs(cfg.MoreSpecs, api); err != nil {
			return nil, err
		}
	}
	moreAPIs, moreNames := MoreYAML(more)
	// A build from before --admin-address reads its admin port from the
	// config; a later one only warns about it there.
	adminFlag := OffersAdminAddress(cfg.Proxy)
	adminYAML := ""
	if !adminFlag {
		adminYAML = fmt.Sprintf("admin:\n  address: \"tcp://%s\"\n", adminAddr)
	}
	yaml := fmt.Sprintf(`%slisteners:
  apps:
    address: "tcp://%s"
exporters:
  - otlp:
      endpoint: http://%s
%stelemetry:
  otlp:
    endpoint: http://%s%s
    metricInterval: %s
%s%sapis:
  %s:
    hosts: [localhost]
    spec: %q
    allowInternalIPs: true
%sintegrations:
  - id: bench-shop
    apis: [%s%s]
`, adminYAML, proxyAddr, receiver.Addr, DiskQueueYAML(cfg.DiskQueue, work), receiver.Addr, fakes.TelemetryPath, cfg.metricInterval(), resource, RetiredPprofYAML(profileAddr != ""), api, spec, moreAPIs, api, moreNames)
	for path, data := range map[string][]byte{cert: vendorCert, conf: []byte(yaml)} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return nil, err
		}
	}
	args := ProxyArgs(conf, cert, profileAddr)
	if adminFlag {
		args = append(args, "--admin-address", "tcp://"+adminAddr)
	}
	program, programArgs := ProxyCommand(cfg.ProxyCPUs, cfg.Proxy, args)
	cmd := exec.CommandContext(context.Background(), program, programArgs...) //nolint:gosec // the proxy the person built
	logFile, err := os.Create(filepath.Join(work, "proxy.log"))               //nolint:gosec // in our own temporary folder
	if err != nil {
		return nil, err
	}
	// What the proxy prints goes to its log file and, line by line as it
	// happens, to the console (the job log), each line marked "proxy:".
	var logs io.Writer = logFile
	if cfg.Out != nil {
		logs = io.MultiWriter(logFile, NewPrefixWriter(cfg.Out, "proxy: "))
	}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the proxy could not be started: %w", err)
	}
	p := &proxyProcess{cmd: cmd, addr: proxyAddr, profileAddr: pagesAt(profileAddr, adminAddr)}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-exited:
			log, _ := os.ReadFile(logFile.Name())
			return nil, fmt.Errorf("%w (%w): %s", errProxyStopped, err, strings.TrimSpace(string(log)))
		default:
		}
		if ready(adminAddr) {
			return p, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	p.stop()
	return nil, errProxyNotReady
}

// ready says whether the admin port answers /readyz with 200.
func ready(adminAddr string) bool {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://"+adminAddr+"/readyz", http.NoBody)
	if err != nil {
		return false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (p *proxyProcess) stop() {
	_ = p.cmd.Process.Signal(syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = p.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = p.cmd.Process.Kill()
	}
}

// cpuTicks is the processor time the proxy has used so far, user and
// system, in hundredths of a second. It comes from /proc where there is
// one (Linux), else from ps (macOS).
func (p *proxyProcess) cpuTicks() (int64, error) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", p.cmd.Process.Pid))
	if err != nil {
		out, psErr := exec.CommandContext(context.Background(), "ps", "-o", "time=", "-p", strconv.Itoa(p.cmd.Process.Pid)).Output() //nolint:gosec // ps with our own child's number
		if psErr != nil {
			return 0, fmt.Errorf("%w: %w", errProcStat, psErr)
		}
		return ParsePSTime(string(out))
	}
	// The name in brackets may hold spaces; the fields count from after it.
	rest := string(raw[strings.LastIndexByte(string(raw), ')')+2:])
	f := strings.Fields(rest)
	if len(f) < 13 {
		return 0, errProcStat
	}
	user, _ := strconv.ParseInt(f[11], 10, 64)
	system, _ := strconv.ParseInt(f[12], 10, 64)
	return user + system, nil
}

// ParsePSTime reads the time column of ps ("0:12.34", "1:02:03.50",
// "00:00:07" or "2-03:04:05") as hundredths of a second.
func ParsePSTime(text string) (int64, error) {
	text = strings.TrimSpace(text)
	var days int64
	if d, rest, ok := strings.Cut(text, "-"); ok {
		n, err := strconv.ParseInt(d, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: %q", errPSTime, text)
		}
		days, text = n, rest
	}
	var seconds float64
	for _, part := range strings.Split(text, ":") {
		n, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, fmt.Errorf("%w: %q", errPSTime, text)
		}
		seconds = seconds*60 + n
	}
	return int64(math.Round((float64(days)*86400 + seconds) * 100)), nil
}

// residentKB is the proxy's resident memory now, in kilobytes: from
// /proc where there is one (Linux), else from ps (macOS).
func (p *proxyProcess) residentKB() int {
	if raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", p.cmd.Process.Pid)); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if f := strings.Fields(line); len(f) >= 2 && f[0] == "VmRSS:" {
				kb, _ := strconv.Atoi(f[1])
				return kb
			}
		}
		return 0
	}
	out, err := exec.CommandContext(context.Background(), "ps", "-o", "rss=", "-p", strconv.Itoa(p.cmd.Process.Pid)).Output() //nolint:gosec // ps with our own child's number
	if err != nil {
		return 0
	}
	kb, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return kb
}

// sampleMemory reads the proxy's resident memory once a second until the
// returned function is called, which gives the highest value in kilobytes.
func (p *proxyProcess) sampleMemory() func() int {
	var mu sync.Mutex
	peak := 0
	stop := make(chan struct{})
	done := make(chan struct{})
	read := func() {
		kb := p.residentKB()
		mu.Lock()
		peak = max(peak, kb)
		mu.Unlock()
	}
	go func() {
		defer close(done)
		read()
		for {
			select {
			case <-stop:
				read()
				return
			case <-time.After(time.Second):
				read()
			}
		}
	}()
	return func() int {
		close(stop)
		<-done
		mu.Lock()
		defer mu.Unlock()
		return peak
	}
}

// MoreAPI is one more api for the proxy to load: named after its folder,
// on a host of its own that no call is sent to.
type MoreAPI struct{ Name, Host, Spec string }

// MoreAPIs finds the spec in every folder of dir, except the folder named
// skip (the api the calls go to, which is loaded anyway).
func MoreAPIs(dir, skip string) ([]MoreAPI, error) {
	// The proxy reads a relative spec path from the folder of its config file,
	// which is a temporary one, so the paths must be absolute.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	folders, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var more []MoreAPI
	for _, f := range folders {
		if !f.IsDir() || f.Name() == skip {
			continue
		}
		specs, err := filepath.Glob(filepath.Join(dir, f.Name(), "*.openapi.yaml"))
		if err != nil {
			return nil, err
		}
		if len(specs) == 0 {
			continue
		}
		more = append(more, MoreAPI{Name: f.Name(), Host: f.Name() + ".more.test", Spec: specs[len(specs)-1]})
	}
	if len(more) == 0 {
		return nil, fmt.Errorf("%w: no specs in the folders of %s", errNoMoreSpecs, dir)
	}
	return more, nil
}

// MoreYAML writes the extra apis for the proxy's apis section (two spaces
// in) and the names to add to the integration's list of apis.
func MoreYAML(more []MoreAPI) (apis, names string) {
	var b strings.Builder
	for _, m := range more {
		fmt.Fprintf(&b, "  %s:\n    hosts: [%s]\n    spec: %q\n    allowInternalIPs: true\n", m.Name, m.Host, m.Spec)
		names += ", " + m.Name
	}
	return b.String(), names
}
