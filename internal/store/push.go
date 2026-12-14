package store

import (
	"context"
	"encoding/json"
	"time"
)

// PushSub is one browser's Web Push subscription.
type PushSub struct {
	Endpoint string   `json:"endpoint"`
	DeviceID string   `json:"device_id"`
	P256dh   string   `json:"-"`
	Auth     string   `json:"-"`
	Mutes    []string `json:"mutes"` // session ids this browser does not want pushes for
}

// PutPushSub adds or replaces a subscription.
func (s *Store) PutPushSub(ctx context.Context, p PushSub) error {
	m, _ := json.Marshal(nonNil(p.Mutes))
	_, err := s.db.ExecContext(ctx, `INSERT INTO push_subs(endpoint,device_id,p256dh,auth,mutes,created_at) VALUES(?,?,?,?,?,?)
		ON CONFLICT(endpoint) DO UPDATE SET device_id=excluded.device_id, p256dh=excluded.p256dh, auth=excluded.auth, mutes=excluded.mutes`,
		p.Endpoint, p.DeviceID, p.P256dh, p.Auth, string(m), time.Now().UnixMilli())
	return err
}

func nonNil(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

// SetPushMutes updates one subscription's muted sessions.
func (s *Store) SetPushMutes(ctx context.Context, endpoint string, mutes []string) error {
	m, _ := json.Marshal(nonNil(mutes))
	return affected(s.db.ExecContext(ctx, `UPDATE push_subs SET mutes=? WHERE endpoint=?`, string(m), endpoint))
}

// DeletePushSub forgets a subscription.
func (s *Store) DeletePushSub(ctx context.Context, endpoint string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subs WHERE endpoint=?`, endpoint)
	return err
}

// DeletePushSubsOf forgets a device's subscriptions (when it is revoked).
func (s *Store) DeletePushSubsOf(ctx context.Context, deviceID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_subs WHERE device_id=?`, deviceID)
	return err
}

// PushSubs lists every subscription.
func (s *Store) PushSubs(ctx context.Context) ([]PushSub, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT endpoint,device_id,p256dh,auth,mutes FROM push_subs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PushSub{}
	for rows.Next() {
		var p PushSub
		var m string
		if err := rows.Scan(&p.Endpoint, &p.DeviceID, &p.P256dh, &p.Auth, &m); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(m), &p.Mutes)
		out = append(out, p)
	}
	return out, rows.Err()
}
