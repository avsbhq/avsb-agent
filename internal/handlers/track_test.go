package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stubClient struct {
	calls int32
	body  []byte
}

func (s *stubClient) Do(req *http.Request) (*http.Response, error) {
	atomic.AddInt32(&s.calls, 1)
	if req.Body != nil {
		b, _ := io.ReadAll(req.Body)
		s.body = b
	}
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
}

func TestTrackHappyPath(t *testing.T) {
	cache := warmCache(t)
	client := &stubClient{}
	h := Track(cache, client, "", Deps{})
	body, _ := json.Marshal(map[string]interface{}{
		"eventKey": "purchase",
		"payload": map[string]interface{}{
			"value":      99.0,
			"properties": map[string]string{"sku": "A"},
		},
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/track", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", rec.Code)
	}
	// forwardEvent is in a goroutine — wait briefly.
	for i := 0; i < 50; i++ {
		if atomic.LoadInt32(&client.calls) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&client.calls) == 0 {
		t.Fatal("expected outbound forward call")
	}
}

func TestTrackMissingEventKey(t *testing.T) {
	h := Track(warmCache(t), &stubClient{}, "", Deps{})
	req := httptest.NewRequest(http.MethodPost, "/v1/track", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}
