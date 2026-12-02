package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/SherClockHolmes/webpush-go"

	"github.com/IniZio/moor/internal/adapter/store"
	"github.com/IniZio/moor/internal/domain"
	"github.com/IniZio/moor/internal/web"
)

// pusher sends Web Push messages signed with a key pair the portal makes in its database on first use, so an
// operator sets no secret for it. subject is the address the push services may reach the portal at.
type pusher struct {
	db      *store.Store
	box     store.Sealer
	subject string
	client  *http.Client
}

func (p pusher) keys(ctx context.Context) (public, private string, err error) {
	public, private, err = p.db.PushKey(ctx, p.box, func() (string, string, error) {
		priv, pub, err := webpush.GenerateVAPIDKeys()
		return pub, priv, err //nolint:wrapcheck // the library names it
	})
	if err != nil {
		return "", "", fmt.Errorf("web push key: %w", err)
	}
	return public, private, nil
}

func (p pusher) PublicKey(ctx context.Context) (string, error) {
	public, _, err := p.keys(ctx)
	return public, err
}

func (p pusher) Subscribe(ctx context.Context, who domain.Person, sub web.PushSub) error {
	return p.db.SavePushSubscription(ctx, who, store.PushSubscription{Endpoint: sub.Endpoint, P256dh: sub.Keys.P256dh, Auth: sub.Keys.Auth}) //nolint:wrapcheck // the store names it
}

func (p pusher) Unsubscribe(ctx context.Context, endpoint string) error {
	return p.db.DeletePushSubscription(ctx, endpoint) //nolint:wrapcheck // the store names it
}

// Send delivers m to each browser of who, and forgets one its push service says is gone.
func (p pusher) Send(ctx context.Context, who domain.Person, m web.PushMessage) error {
	subs, err := p.db.PushSubscriptions(ctx, who)
	if err != nil || len(subs) == 0 {
		return err //nolint:wrapcheck // the store names it
	}
	public, private, err := p.keys(ctx)
	if err != nil {
		return err
	}
	client := cmp.Or(p.client, &http.Client{Timeout: 15 * time.Second})
	payload, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("push payload: %w", err)
	}
	for _, s := range subs {
		resp, err := webpush.SendNotificationWithContext(ctx, payload, &webpush.Subscription{Endpoint: s.Endpoint, Keys: webpush.Keys{Auth: s.Auth, P256dh: s.P256dh}},
			&webpush.Options{Subscriber: p.subject, VAPIDPublicKey: public, VAPIDPrivateKey: private, TTL: 3600, HTTPClient: client})
		if err != nil {
			return fmt.Errorf("push to %s: %w", s.Endpoint, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
			_ = p.db.DeletePushSubscription(ctx, s.Endpoint)
		}
	}
	return nil
}
