package monitor

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestLocalWindowsTrace(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := (Service{}).Trace(ctx, "", "127.0.0.1", false)
	if err != nil || r.Remote || !strings.Contains(r.Output, "127.0.0.1") {
		t.Fatalf("Windows loopback trace failed: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	if _, err := (Service{}).Trace(ctx, "", "127.0.0.1", false); err == nil {
		t.Fatal("canceled local trace succeeded")
	}
}
