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
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/prometheus/common/promslog"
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

func TestInvalidUTF8TagValueDoesNotBreakScrape(t *testing.T) {
	expiry := 5 * time.Minute
	oldExpiry := sampleExpiry
	sampleExpiry = &expiry
	defer func() { sampleExpiry = oldExpiry }()

	c := &influxDBCollector{
		samples: map[string]*influxDBSample{},
		ch:      make(chan *influxDBSample, 2),
		logger:  promslog.NewNopLogger(),
	}

	write := httptest.NewRecorder()
	c.influxDBPost(write, httptest.NewRequest(http.MethodPost, "/write",
		strings.NewReader("cpu,host=web\xff value=1\nplain value=2")))
	if write.Code != http.StatusNoContent {
		t.Fatalf("write returned status %d: %s", write.Code, write.Body.String())
	}
	for range 2 {
		s := <-c.ch
		c.samples[s.ID] = s
	}

	reg := prometheus.NewRegistry()
	reg.MustRegister(c)
	scrape := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(scrape, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if scrape.Code != http.StatusOK {
		t.Fatalf("scrape returned status %d: %s", scrape.Code, scrape.Body.String())
	}
	for _, want := range []string{"cpu{host=\"web\uFFFD\"} 1", "plain 2"} {
		if !strings.Contains(scrape.Body.String(), want) {
			t.Errorf("scrape output is missing %q:\n%s", want, scrape.Body.String())
		}
	}
}
