// Copyright 2016 The Prometheus Authors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

const (
	original = "namespace_pod.container:container_cpu_usage_seconds_total:sum_rate"
)

var (
	labels = map[string]string{"name1": "value1", "name2": "value2", "name3": "value3", "name4": "value4"}
	name   = "name"
)

func BenchmarkRegexpReplaceInvalid(b *testing.B) {
	b.ReportAllocs()
	invalidChars := regexp.MustCompile("[^a-zA-Z0-9_]")

	for i := 0; i < b.N; i++ {
		invalidChars.ReplaceAllString(original, "_")
	}
}

func BenchmarkHardcodedReplace(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var newString = original
		ReplaceInvalidChars(&newString)
	}
}

func BenchmarkSprintfArray(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		// Calculate a consistent unique ID for the sample.
		labelnames := make([]string, 0, len(labels))
		for k := range labels {
			labelnames = append(labelnames, k)
		}
		sort.Strings(labelnames)
		parts := make([]string, 0, len(labels)*2+1)
		parts = append(parts, name)
		for _, l := range labelnames {
			parts = append(parts, l, labels[l])
		}
		fmt.Sprintf("%q", parts)
	}
}

func BenchmarkStringJoin(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {

		// Calculate a consistent unique ID for the sample.
		labelnames := make([]string, 0, len(labels))
		for k := range labels {
			labelnames = append(labelnames, k)
		}
		sort.Strings(labelnames)
		parts := make([]string, 0, len(labels)*2+1)
		parts = append(parts, name)
		for _, l := range labelnames {
			parts = append(parts, l, labels[l])
		}
		strings.Join(parts, ".")
	}
}

func gzipBody(t *testing.T, payload string) *bytes.Buffer {
	t.Helper()

	var buf bytes.Buffer
	gzipWriter := gzip.NewWriter(&buf)
	if _, err := gzipWriter.Write([]byte(payload)); err != nil {
		t.Fatalf("failed to write gzip body: %v", err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatalf("failed to close gzip writer: %v", err)
	}
	return &buf
}

// waitForSample polls the collector until a sample with the given ID
// appears, since samples are processed asynchronously from a channel.
func waitForSample(t *testing.T, c *influxDBCollector, id string) *influxDBSample {
	t.Helper()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		sample, ok := c.samples[id]
		c.mu.Unlock()
		if ok {
			return sample
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("sample %q did not appear in collector", id)
	return nil
}

func TestInfluxDBPostGzip(t *testing.T) {
	collector := newInfluxDBCollector(slog.New(slog.NewTextHandler(io.Discard, nil)))

	// A payload as an official InfluxDB client would send it on the wire:
	// line protocol compressed with gzip.
	payload := "test,env=prod value=42,usage=0.5\n"
	req := httptest.NewRequest(http.MethodPost, "/write?precision=ns", gzipBody(t, payload))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()

	collector.influxDBPost(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected status %d, got %d (body: %s)", http.StatusNoContent, rec.Code, rec.Body.String())
	}

	// The "value" field keeps the measurement name, other fields are suffixed.
	valueSample := waitForSample(t, collector, "test.env.prod")
	if valueSample.Name != "test" {
		t.Errorf("expected sample name %q, got %q", "test", valueSample.Name)
	}
	if valueSample.Value != 42 {
		t.Errorf("expected sample value 42, got %v", valueSample.Value)
	}
	if valueSample.Labels["env"] != "prod" {
		t.Errorf("expected label env=prod, got %v", valueSample.Labels)
	}

	usageSample := waitForSample(t, collector, "test_usage.env.prod")
	if usageSample.Name != "test_usage" {
		t.Errorf("expected sample name %q, got %q", "test_usage", usageSample.Name)
	}
	if usageSample.Value != 0.5 {
		t.Errorf("expected sample value 0.5, got %v", usageSample.Value)
	}
}

func TestInfluxDBPostGzipInvalidBody(t *testing.T) {
	collector := newInfluxDBCollector(slog.New(slog.NewTextHandler(io.Discard, nil)))

	req := httptest.NewRequest(http.MethodPost, "/write?precision=ns", strings.NewReader("this is not gzip"))
	req.Header.Set("Content-Encoding", "gzip")
	rec := httptest.NewRecorder()

	collector.influxDBPost(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d (body: %s)", http.StatusInternalServerError, rec.Code, rec.Body.String())
	}
}
