package server

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/Autumn-27/artex/traffic"
)

// jsonlImportInterval is how often the background importer below tails every
// task's egress-audit/<id>/traffic.jsonl for newly appended worker-mitm
// records. The live :8788 proxy is interactive (sub-second matters); this
// loop backs findings evidence for autonomous agent traffic instead, where a
// few seconds of lag is immaterial.
const jsonlImportInterval = 10 * time.Second

// jsonlImportOffsetFile is the sidecar that remembers how many bytes of a
// task's traffic.jsonl this process has already imported, so a restart
// resumes instead of re-importing (duplicate exchange rows) or silently
// skipping ahead (lost evidence). It lives beside traffic.jsonl itself,
// under the same bind mount, so it survives a container rebuild the same
// way the JSONL it tracks does.
const jsonlImportOffsetFile = ".traffic-import-offset"

// workerMITMLine is one line as written by sandbox.TrafficRecorder.logExchange
// to a per-task egress-audit/<id>/traffic.jsonl file (see sandbox/record.go,
// TrafficRecorder.MITMConnect). Decoded here, not in package traffic, so the
// traffic package stays free of any on-disk JSONL format of ours.
type workerMITMLine struct {
	Host              string              `json:"host"`
	Method            string              `json:"method"`
	URL               string              `json:"url"`
	RequestHeaders    map[string][]string `json:"request_headers"`
	Status            int                 `json:"status"`
	ResponseHeaders   map[string][]string `json:"response_headers"`
	RequestBodyB64    string              `json:"request_body_b64"`
	ResponseBodyB64   string              `json:"response_body_b64"`
	RequestTruncated  bool                `json:"request_truncated"`
	ResponseTruncated bool                `json:"response_truncated"`
	TS                string              `json:"ts"`
}

// toRecordedExchange converts one decoded JSONL line into the exchange the
// traffic index records. request_body_b64/response_body_b64 that fail to
// decode are treated as empty rather than rejecting the whole line: a
// truncated/corrupt body is still worth an exchange row for its headers,
// status and URL.
func (l workerMITMLine) toRecordedExchange() (traffic.RecordedExchange, error) {
	if l.Host == "" || l.Method == "" {
		return traffic.RecordedExchange{}, fmt.Errorf("missing host or method")
	}
	u, err := url.Parse(l.URL)
	if err != nil {
		return traffic.RecordedExchange{}, fmt.Errorf("parse url %q: %w", l.URL, err)
	}
	// MITMConnect logs req.URL.String() from an origin-form request line
	// (e.g. "GET /apis/userinfo HTTP/1.1") read inside an already-established
	// CONNECT tunnel, so it carries no scheme/host of its own; both are the
	// tunnel's target, logged separately as "host".
	if u.Scheme == "" {
		u.Scheme = "https"
	}
	if u.Host == "" {
		u.Host = l.Host
	}
	reqBody, _ := base64.StdEncoding.DecodeString(l.RequestBodyB64)
	respBody, _ := base64.StdEncoding.DecodeString(l.ResponseBodyB64)
	at, err := time.Parse(time.RFC3339Nano, l.TS)
	if err != nil {
		at = time.Time{}
	}
	return traffic.RecordedExchange{
		Method:         l.Method,
		URL:            u,
		RequestHeader:  http.Header(l.RequestHeaders),
		RequestBody:    reqBody,
		RawHost:        l.Host,
		Status:         l.Status,
		ResponseHeader: http.Header(l.ResponseHeaders),
		ResponseBody:   respBody,
		At:             at,
	}, nil
}

// startJSONLTrafficImporter runs for the life of the manager (stopped by
// closing m.jsonlImportStop, from Close) importing every task's worker-mitm
// JSONL traffic log into the shared traffic index, the same storage path a
// live :8788 capture uses (exchange row, body spill/blob, full-text index),
// so autonomous agent traffic becomes searchable and bindable to findings
// exactly like interactively captured traffic.
//
// This exists because worker Bash/HTTP traffic never transits the panel's
// own recording proxy in the containerized sandbox topology (upstream
// github.com/Autumn-27/artex#919); sandbox.TrafficRecorder already records
// it same-hop to this flat per-task JSONL file, but until this importer
// nothing read it back in: findings bound no raw evidence even with
// traffic_capture=true, because the index backing both the Traffic page and
// bind_finding_traffic only ever held interactively captured traffic.
func (m *Manager) startJSONLTrafficImporter() {
	if m.traffic == nil {
		return
	}
	root := filepath.Join(m.dir, "egress-audit")
	m.jsonlImportStop = make(chan struct{})
	stop := m.jsonlImportStop
	tr := m.traffic
	go func() {
		ticker := time.NewTicker(jsonlImportInterval)
		defer ticker.Stop()
		for {
			importAllTaskTrafficJSONL(root, tr)
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
}

// importAllTaskTrafficJSONL imports every task directory's traffic.jsonl
// once. A single task's read/parse error is logged and skipped; it never
// stops the others, and the same task is retried next tick.
func importAllTaskTrafficJSONL(root string, tr *traffic.Traffic) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return // no egress-audit dir yet: no task has run under the sandbox
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		taskDir := filepath.Join(root, e.Name())
		if err := importTaskTrafficJSONL(taskDir, tr); err != nil {
			log.Printf("[traffic/import] %s: %v", e.Name(), err)
		}
	}
}

// importTaskTrafficJSONL tails one task's traffic.jsonl from its last saved
// offset, importing every newly appended complete line. The offset only
// ever advances past a complete, successfully-read line: a line still being
// written when this runs is left for the next tick instead of being read
// half-written and permanently skipped.
func importTaskTrafficJSONL(taskDir string, tr *traffic.Traffic) error {
	path := filepath.Join(taskDir, "traffic.jsonl")
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // this task has no worker-mitm traffic (interactive-only, or none yet)
		}
		return err
	}
	offset := readImportOffset(taskDir)
	if fi.Size() <= offset {
		return nil // nothing new; a shrunk/rotated file is never read backwards
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(offset, 0); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(f, 256<<10)
	consumed := offset
	imported := 0
	for {
		line, rerr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			consumed += int64(len(line))
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				var l workerMITMLine
				if jerr := json.Unmarshal(trimmed, &l); jerr != nil {
					log.Printf("[traffic/import] %s: skip malformed line: %v", filepath.Base(taskDir), jerr)
				} else if ex, cerr := l.toRecordedExchange(); cerr != nil {
					log.Printf("[traffic/import] %s: skip entry: %v", filepath.Base(taskDir), cerr)
				} else {
					ex.TaskID = filepath.Base(taskDir)
					tr.ImportRecordedExchange(ex)
					imported++
				}
			}
		} else {
			// Partial final line (still being written): stop here, re-read it
			// whole next tick. Do not advance consumed past it.
			break
		}
		if rerr != nil {
			break
		}
	}
	if consumed > offset {
		writeImportOffset(taskDir, consumed)
	}
	if imported > 0 {
		log.Printf("[traffic/import] %s: imported %d exchange(s)", filepath.Base(taskDir), imported)
	}
	return nil
}

func readImportOffset(taskDir string) int64 {
	b, err := os.ReadFile(filepath.Join(taskDir, jsonlImportOffsetFile))
	if err != nil {
		return 0
	}
	var off int64
	if _, err := fmt.Sscanf(string(bytes.TrimSpace(b)), "%d", &off); err != nil {
		return 0
	}
	return off
}

func writeImportOffset(taskDir string, offset int64) {
	tmp := filepath.Join(taskDir, jsonlImportOffsetFile+".tmp")
	final := filepath.Join(taskDir, jsonlImportOffsetFile)
	if err := os.WriteFile(tmp, []byte(fmt.Sprintf("%d", offset)), 0o640); err != nil {
		log.Printf("[traffic/import] write offset: %v", err)
		return
	}
	if err := os.Rename(tmp, final); err != nil {
		log.Printf("[traffic/import] rename offset: %v", err)
	}
}
