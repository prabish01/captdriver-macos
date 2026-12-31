package main

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/libp2p/zeroconf/v2"
)

const (
	version  = "1.0.0"
	ippPath  = "/ipp/print"
	maxUpld  = 1 << 30
	maxQueue = 50
)

type job struct {
	id       int
	name     string
	user     string
	from     string
	file     string
	copies   int
	state    int // IPP job-state: 3 pending, 4 held, 5 processing, 7 cancelled, 8 aborted, 9 completed
	reason   string
	pages    int
	created  time.Time
	finished time.Time
	cancel   context.CancelFunc
	ctx      context.Context
}

type server struct {
	mu      sync.Mutex
	jobs    []*job
	nextID  int
	queue   chan *job
	reason  string // printer problem, "" = none
	started time.Time
	host    string
	port    int
	tmp     string
	open    func() (link, error)
	present func() bool
}

func newServer(host string, port int, tmp string, open func() (link, error), present func() bool) *server {
	s := &server{nextID: 1, queue: make(chan *job, maxQueue), started: time.Now(),
		host: host, port: port, tmp: tmp, open: open, present: present}
	go s.work()
	return s
}

func (s *server) uuid() string {
	h := sha1.Sum([]byte("lbp2900:" + s.host))
	h[6], h[8] = h[6]&0x0F|0x50, h[8]&0x3F|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[0:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func (s *server) title() string { return "Canon LBP2900 @ " + s.host }

// work prints queued jobs one at a time.
func (s *server) work() {
	for j := range s.queue {
		s.mu.Lock()
		if j.state != 3 {
			s.mu.Unlock()
			os.Remove(j.file)
			continue
		}
		j.state, j.reason = 5, "job-printing"
		s.mu.Unlock()

		err := s.print(j)
		os.Remove(j.file)
		s.mu.Lock()
		s.reason = ""
		j.finished = time.Now()
		switch {
		case err == nil:
			j.state, j.reason = 9, "job-completed-successfully"
		case j.ctx.Err() != nil:
			j.state, j.reason = 7, "job-canceled-by-user"
		default:
			j.state, j.reason = 8, "aborted-by-system"
		}
		log.Printf("job %d: state %d, %d pages, error: %v", j.id, j.state, j.pages, err)
		s.mu.Unlock()
		j.cancel()
	}
}

func (s *server) setReason(r string) {
	s.mu.Lock()
	s.reason = r
	s.mu.Unlock()
}

func (s *server) print(j *job) error {
	// Check the whole file first, so a damaged one never leaves half a job in the printer.
	each := func(f func(*page) error) error {
		in, err := os.Open(j.file)
		if err != nil {
			return err
		}
		defer in.Close()
		return readPages(in, f)
	}
	if err := each(func(*page) error { return j.ctx.Err() }); err != nil {
		return err
	}

	var l link
	for waited := 0; ; waited++ {
		var err error
		if l, err = s.open(); err == nil {
			break
		}
		if waited == 0 {
			log.Printf("job %d: %v, waiting", j.id, err)
		}
		s.setReason("offline-report")
		if waited > 600 {
			return err
		}
		select {
		case <-j.ctx.Done():
			return j.ctx.Err()
		case <-time.After(time.Second):
		}
	}
	defer l.Close()
	s.setReason("")

	p := &printer{ctx: j.ctx, l: l, tick: time.Second, notify: s.setReason}
	err := p.beginJob()
	for c := 0; c < j.copies && err == nil; c++ {
		err = each(func(pg *page) error {
			if err := p.printPage(pg); err != nil {
				return err
			}
			s.mu.Lock()
			j.pages++
			s.mu.Unlock()
			return nil
		})
	}
	if err == nil {
		err = p.endJob()
	}
	if err != nil {
		p.abort()
	}
	return err
}

var formats = []string{"image/urf", "image/pwg-raster", "image/jpeg", "application/octet-stream"}

func mediaCol(p paper) []attr {
	return []attr{
		cols("media-size", []attr{ints("x-dimension", tInt, p.w), ints("y-dimension", tInt, p.h)}),
		ints("media-top-margin", tInt, 500), ints("media-bottom-margin", tInt, 500),
		ints("media-left-margin", tInt, 500), ints("media-right-margin", tInt, 500),
		strs("media-source", tKeyword, "auto"), strs("media-type", tKeyword, "stationery"),
	}
}

func (s *server) printerAttrs(host string) []attr {
	uri := "ipp://" + host + ippPath
	s.mu.Lock()
	state, reason, queued := 3, s.reason, 0
	for _, j := range s.jobs {
		if j.state == 5 {
			state = 4
			queued++
		} else if j.state == 3 {
			queued++
		}
	}
	s.mu.Unlock()
	if reason == "" && state == 3 && !s.present() {
		reason = "offline-report"
	}
	if reason == "" {
		reason = "none"
	}
	var names []string
	var db [][]attr
	for _, p := range papers {
		names = append(names, p.name)
		db = append(db, mediaCol(p))
	}
	up := int(time.Since(s.started).Seconds()) + 1
	return []attr{
		strs("printer-uri-supported", tURI, uri),
		strs("uri-security-supported", tKeyword, "none"),
		strs("uri-authentication-supported", tKeyword, "none"),
		strs("printer-name", tName, "Canon LBP2900"),
		strs("printer-info", tText, s.title()),
		strs("printer-location", tText, ""),
		strs("printer-make-and-model", tText, "Canon LBP2900"),
		strs("printer-device-id", tText, "MFG:Canon;MDL:LBP2900;CMD:URF,PWGRaster,JPEG;"),
		strs("printer-uuid", tURI, "urn:uuid:"+s.uuid()),
		strs("printer-more-info", tURI, "http://"+host+"/"),
		strs("printer-supply-info-uri", tURI, "http://"+host+"/"),
		strs("printer-firmware-name", tName, "captdriver"),
		strs("printer-firmware-string-version", tText, version),
		strs("printer-kind", tKeyword, "document", "photo"),
		ints("printer-state", tEnum, state),
		strs("printer-state-reasons", tKeyword, reason),
		strs("printer-state-message", tText, ""),
		ints("printer-up-time", tInt, up),
		ints("printer-config-change-time", tInt, 1),
		ints("printer-state-change-time", tInt, 1),
		boolean("printer-is-accepting-jobs", true),
		ints("queued-job-count", tInt, queued),
		strs("ipp-versions-supported", tKeyword, "1.1", "2.0"),
		strs("ipp-features-supported", tKeyword, "airprint-1.4", "ipp-everywhere"),
		ints("operations-supported", tEnum, 2, 4, 5, 6, 8, 9, 10, 11, 0x39, 0x3B, 0x3C),
		boolean("multiple-document-jobs-supported", false),
		ints("multiple-operation-time-out", tInt, 120),
		strs("charset-configured", tCharset, "utf-8"),
		strs("charset-supported", tCharset, "utf-8"),
		strs("natural-language-configured", tLang, "en"),
		strs("generated-natural-language-supported", tLang, "en"),
		strs("document-format-default", tMime, "application/octet-stream"),
		strs("document-format-supported", tMime, formats...),
		strs("compression-supported", tKeyword, "none"),
		strs("pdl-override-supported", tKeyword, "attempted"),
		strs("urf-supported", tKeyword, "W8", "SRGB24", "CP99", "RS600", "DM1", "V1.4"),
		res("pwg-raster-document-resolution-supported", 600),
		strs("pwg-raster-document-type-supported", tKeyword, "sgray_8", "srgb_8"),
		strs("pwg-raster-document-sheet-back", tKeyword, "normal"),
		boolean("color-supported", false),
		ints("pages-per-minute", tInt, 12),
		ints("copies-default", tInt, 1), rng("copies-supported", 1, 99),
		strs("sides-default", tKeyword, "one-sided"), strs("sides-supported", tKeyword, "one-sided"),
		strs("print-color-mode-default", tKeyword, "monochrome"),
		strs("print-color-mode-supported", tKeyword, "auto", "monochrome"),
		ints("print-quality-default", tEnum, 4), ints("print-quality-supported", tEnum, 4),
		res("printer-resolution-default", 600), res("printer-resolution-supported", 600),
		ints("orientation-requested-default", tEnum, 3), ints("orientation-requested-supported", tEnum, 3, 4),
		ints("finishings-default", tEnum, 3), ints("finishings-supported", tEnum, 3),
		strs("output-bin-default", tKeyword, "face-down"), strs("output-bin-supported", tKeyword, "face-down"),
		strs("print-content-optimize-default", tKeyword, "auto"), strs("print-content-optimize-supported", tKeyword, "auto"),
		strs("print-scaling-default", tKeyword, "auto"), strs("print-scaling-supported", tKeyword, "auto"),
		strs("job-creation-attributes-supported", tKeyword, "copies", "media", "media-col", "sides", "print-color-mode",
			"print-quality", "printer-resolution", "orientation-requested", "output-bin"),
		strs("media-default", tKeyword, papers[0].name),
		strs("media-ready", tKeyword, papers[0].name),
		strs("media-supported", tKeyword, names...),
		cols("media-col-default", mediaCol(papers[0])),
		cols("media-col-ready", mediaCol(papers[0])),
		cols("media-col-database", db...),
		strs("media-col-supported", tKeyword, "media-size", "media-top-margin", "media-bottom-margin",
			"media-left-margin", "media-right-margin", "media-source", "media-type"),
		cols("media-size-supported", sizes()...),
		ints("media-top-margin-supported", tInt, 500), ints("media-bottom-margin-supported", tInt, 500),
		ints("media-left-margin-supported", tInt, 500), ints("media-right-margin-supported", tInt, 500),
		strs("media-source-supported", tKeyword, "auto"), strs("media-type-supported", tKeyword, "stationery"),
		strs("overrides-supported", tKeyword, "document-numbers", "pages"),
		strs("which-jobs-supported", tKeyword, "completed", "not-completed"),
		strs("identify-actions-default", tKeyword, "display"), strs("identify-actions-supported", tKeyword, "display"),
		strs("marker-names", tName, "Toner"), strs("marker-types", tKeyword, "toner"),
		strs("marker-colors", tName, "#000000"), ints("marker-levels", tInt, -2),
	}
}

func sizes() (cs [][]attr) {
	for _, p := range papers {
		cs = append(cs, []attr{ints("x-dimension", tInt, p.w), ints("y-dimension", tInt, p.h)})
	}
	return
}

func (s *server) jobAttrs(j *job, host string) []attr {
	at := func(name string, t time.Time) attr {
		if t.IsZero() {
			return attr{name, []value{{tag: tNoValue}}}
		}
		return ints(name, tInt, int(t.Sub(s.started).Seconds())+1)
	}
	return []attr{
		ints("job-id", tInt, j.id),
		strs("job-uri", tURI, fmt.Sprintf("ipp://%s%s/%d", host, ippPath, j.id)),
		strs("job-printer-uri", tURI, "ipp://"+host+ippPath),
		strs("job-name", tName, j.name),
		strs("job-originating-user-name", tName, j.user),
		ints("job-state", tEnum, j.state),
		strs("job-state-reasons", tKeyword, j.reason),
		ints("job-impressions-completed", tInt, j.pages),
		ints("job-media-sheets-completed", tInt, j.pages),
		ints("job-printer-up-time", tInt, int(time.Since(s.started).Seconds())+1),
		at("time-at-creation", j.created), at("time-at-processing", j.created), at("time-at-completed", j.finished),
	}
}

func filter(as []attr, r *request, always ...string) []attr {
	want := map[string]bool{}
	for _, v := range r.attrs["requested-attributes"] {
		want[string(v.b)] = true
	}
	everything := len(want) == 0 || want["all"] || want["printer-description"] || want["job-template"] || want["job-description"]
	var out []attr
	for _, a := range as {
		if want[a.name] || slices.Contains(always, a.name) || everything && a.name != "media-col-database" {
			out = append(out, a)
		}
	}
	return out
}

const (
	stOK        = 0
	stBad       = 0x400
	stForbidden = 0x401
	stNotPoss   = 0x404
	stNotFound  = 0x406
	stFormat    = 0x40A
	stCompress  = 0x40F
	stOp        = 0x501
	stVersion   = 0x503
	stBusy      = 0x507
)

func (s *server) newJob(r *request, from string) *job {
	clean := func(v, def string) string {
		if v == "" {
			return def
		}
		return v[:min(len(v), 200)]
	}
	j := &job{name: clean(r.str("job-name"), clean(r.str("document-name"), "Untitled")), user: clean(r.str("requesting-user-name"), "guest"),
		from: from, copies: min(max(r.int("copies", 1), 1), 99), state: 4, reason: "job-incoming", created: time.Now()}
	j.ctx, j.cancel = context.WithCancel(context.Background())
	s.mu.Lock()
	defer s.mu.Unlock()
	j.id = s.nextID
	s.nextID++
	s.jobs = append(s.jobs, j)
	if n := len(s.jobs); n > 200 && s.jobs[0].state >= 7 {
		s.jobs = s.jobs[1:]
	}
	return j
}

func (s *server) fail(j *job) {
	s.mu.Lock()
	j.state, j.reason, j.finished = 8, "aborted-by-system", time.Now()
	s.mu.Unlock()
	j.cancel()
}

func (s *server) receive(j *job, body io.Reader) int {
	f, err := os.CreateTemp(s.tmp, "job*.prn")
	if err != nil {
		log.Print(err)
		s.fail(j)
		return stBusy
	}
	n, err := io.Copy(f, body)
	f.Close()
	if err != nil || n == 0 {
		log.Printf("job %d: upload failed after %d bytes: %v", j.id, n, err)
		os.Remove(f.Name())
		s.fail(j)
		return stBad
	}
	log.Printf("job %d: received %d bytes from %s", j.id, n, j.from)
	s.mu.Lock()
	if j.state != 4 { // cancelled while uploading
		s.mu.Unlock()
		os.Remove(f.Name())
		return stNotPoss
	}
	j.file, j.state, j.reason = f.Name(), 3, "none"
	s.mu.Unlock()
	select {
	case s.queue <- j:
		return stOK
	default:
		os.Remove(f.Name())
		s.fail(j)
		return stBusy
	}
}

func (s *server) find(r *request) *job {
	id := r.int("job-id", 0)
	if u := r.str("job-uri"); u != "" {
		fmt.Sscan(u[strings.LastIndex(u, "/")+1:], &id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, j := range s.jobs {
		if j.id == id {
			return j
		}
	}
	return nil
}

func (s *server) cancelJob(j *job) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j.state >= 7 {
		return false
	}
	if j.state != 5 {
		j.state, j.reason, j.finished = 7, "job-canceled-by-user", time.Now()
	}
	j.cancel()
	return true
}

func (s *server) ServeHTTP(w http.ResponseWriter, hr *http.Request) {
	if hr.Method != http.MethodPost {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><title>Canon LBP2900</title><p>The Canon LBP2900 is shared from this computer. "+
			"Choose it in the Print screen of your phone or laptop.</p>")
		return
	}
	if hr.Header.Get("Content-Type") != "application/ipp" {
		http.Error(w, "IPP only", http.StatusUnsupportedMediaType)
		return
	}
	body := http.MaxBytesReader(w, hr.Body, maxUpld)
	r, err := readRequest(body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	from, _, _ := net.SplitHostPort(hr.RemoteAddr)
	ip := net.ParseIP(strings.Split(from, "%")[0])
	local := ip != nil && ip.IsLoopback()
	status := stOK
	var group byte
	var groups [][]attr

	needJob := func() *job {
		j := s.find(r)
		if j == nil {
			status = stNotFound
		} else if j.from != from && !local {
			j, status = nil, stForbidden
		}
		return j
	}
	format := func() bool {
		if f := r.str("document-format"); f != "" && !slices.Contains(formats, f) {
			status = stFormat
			return false
		}
		if c := r.str("compression"); c != "" && c != "none" {
			status = stCompress
			return false
		}
		return true
	}
	show := func(j *job) {
		s.mu.Lock()
		groups = append(groups, filter(s.jobAttrs(j, hr.Host), r, "job-id", "job-uri", "job-state", "job-state-reasons"))
		s.mu.Unlock()
		group = tagJob
	}

	switch {
	case r.major != 1 && r.major != 2:
		status = stVersion
	default:
		switch r.op {
		case 2: // Print-Job
			if format() {
				j := s.newJob(r, from)
				status = s.receive(j, body)
				show(j)
			}
		case 4: // Validate-Job
			format()
		case 5: // Create-Job
			j := s.newJob(r, from)
			time.AfterFunc(10*time.Minute, func() { // the document never came
				s.mu.Lock()
				held := j.state == 4
				s.mu.Unlock()
				if held {
					s.cancelJob(j)
				}
			})
			show(j)
		case 6: // Send-Document
			if j := needJob(); j != nil && format() {
				s.mu.Lock()
				waiting := j.state == 4 && j.file == ""
				s.mu.Unlock()
				if waiting {
					status = s.receive(j, body)
				} else {
					status = stNotPoss
				}
				show(j)
			}
		case 8: // Cancel-Job
			if j := needJob(); j != nil && !s.cancelJob(j) {
				status = stNotPoss
			}
		case 0x39: // Cancel-My-Jobs
			s.mu.Lock()
			all := slices.Clone(s.jobs)
			s.mu.Unlock()
			for _, j := range all {
				if j.from == from {
					s.cancelJob(j)
				}
			}
		case 0x3B, 0x3C: // Close-Job, Identify-Printer
		case 9: // Get-Job-Attributes
			if j := needJob(); j != nil {
				show(j)
			}
		case 10: // Get-Jobs
			group = tagJob
			done := r.str("which-jobs") == "completed"
			limit := r.int("limit", 100)
			if _, ok := r.attrs["requested-attributes"]; !ok {
				r.attrs["requested-attributes"] = []value{{b: []byte("job-id")}, {b: []byte("job-uri")}}
			}
			s.mu.Lock()
			for _, j := range s.jobs {
				if j.state >= 7 == done && len(groups) < limit && (j.from == from || local) {
					groups = append(groups, filter(s.jobAttrs(j, hr.Host), r))
				}
			}
			s.mu.Unlock()
		case 11: // Get-Printer-Attributes
			group = tagPrinter
			groups = [][]attr{filter(s.printerAttrs(hr.Host), r)}
		default:
			status = stOp
		}
	}

	m := &msg{out: []byte{r.major, r.minor}}
	if status == stVersion {
		m.out = []byte{2, 0}
	}
	m.out = binary.BigEndian.AppendUint16(m.out, uint16(status))
	m.out = binary.BigEndian.AppendUint32(m.out, r.id)
	m.out = append(m.out, tagOperation)
	m.add(strs("attributes-charset", tCharset, "utf-8"), strs("attributes-natural-language", tLang, "en"))
	for _, g := range groups {
		m.out = append(m.out, group)
		m.add(g...)
	}
	m.out = append(m.out, tagEnd)
	w.Header().Set("Content-Type", "application/ipp")
	w.Write(m.out)
}

func addresses() string {
	as, _ := net.InterfaceAddrs()
	var out []string
	for _, a := range as {
		out = append(out, a.String())
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

// announce tells phones and laptops about the printer (Bonjour/AirPrint) and
// starts again whenever the network changes.
func (s *server) announce(ctx context.Context) {
	txt := []string{"txtvers=1", "qtotal=1", "rp=" + ippPath[1:], "ty=Canon LBP2900", "product=(LBP2900)", "note=",
		"pdl=image/urf,image/pwg-raster,image/jpeg", "URF=W8,SRGB24,CP99,RS600,DM1,V1.4", "Color=F", "Duplex=F", "Copies=T",
		"kind=document,photo", "PaperMax=legal-A4", "air=none", "UUID=" + s.uuid()}
	var z *zeroconf.Server
	for last := ""; ; {
		if now := addresses(); now != last || z == nil {
			if z != nil {
				z.Shutdown()
			}
			var err error
			if z, err = zeroconf.Register(s.title(), "_ipp._tcp,_universal,_print", "local.", s.port, txt, nil); err != nil {
				log.Printf("announce: %v", err)
				z = nil
			}
			last = now
		}
		select {
		case <-ctx.Done():
			if z != nil {
				z.Shutdown()
			}
			return
		case <-time.After(15 * time.Second):
		}
	}
}

func (s *server) run(ctx context.Context) error {
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", s.port))
	if err != nil {
		return err
	}
	h := &http.Server{Handler: s, ReadHeaderTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute}
	go s.announce(ctx)
	go func() {
		<-ctx.Done()
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		h.Shutdown(c)
	}()
	log.Printf("version %s, sharing %q on port %d", version, s.title(), s.port)
	if err := h.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
