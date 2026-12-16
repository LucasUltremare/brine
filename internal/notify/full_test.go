package notify

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LucasUltremare/brine/internal/store"
)

func TestNotifyFullSkipsViewers(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "brine.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	for i, d := range []store.Device{{ID: "d-full", Role: store.RoleFull}, {ID: "d-view", Role: store.RoleView}, {ID: "d-gone", Role: store.RoleFull}} {
		d.Name, d.CreatedAt = d.ID, now
		if err := st.AddDevice(ctx, d, []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	_ = st.RevokeDevice(ctx, "d-gone")
	for _, dev := range []string{"d-full", "d-view", "d-gone", LocalDevice} {
		if err := st.PutPushSub(ctx, store.PushSub{Endpoint: "https://push.example/" + dev, DeviceID: dev, P256dh: "k", Auth: "a"}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var got []string
	s := &Service{St: st, Send: func(_ context.Context, sub Subscription, m Message, _ time.Duration) error {
		mu.Lock()
		got = append(got, strings.TrimPrefix(sub.Endpoint, "https://push.example/"))
		mu.Unlock()
		if strings.Contains(m.Title+m.Body, "42") {
			t.Errorf("the push holds a number: %+v", m)
		}
		return nil
	}}
	s.NotifyFull(ctx, MCPRequestMessage("r-1", "Claude Code"))
	sort.Strings(got)
	if strings.Join(got, ",") != "d-full,local" {
		t.Fatalf("pushed to %v", got)
	}
	if m := MCPRequestMessage("r-1", "Claude Code"); m.Title != "Claude Code wants to control Brine" || m.URL != "/" {
		t.Fatalf("message: %+v", m)
	}
	var nilSvc *Service
	nilSvc.NotifyFull(ctx, Message{}) // no push service: nothing happens
}
