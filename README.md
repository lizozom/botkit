# botkit

A reusable Go library for building **WhatsApp** group bots. It hides the
whatsmeow lifecycle, pairing, media handling, scheduling, group gating,
observability, and group-membership web auth behind a small, hard-to-misuse
surface — so an app is just its handlers plus a config.

Extracted from the shared plumbing of two production bots
(`whatsapp-nagger`, `amit/whatsapp-mgr`), with the anti-ban lessons from their
Meta post-mortems baked in (manual-only pairing, reactive-only sends,
fail-closed group gating).

- **Design:** [`SPEC.md`](SPEC.md)
- **Usage examples:** [`docs/examples.md`](docs/examples.md)
- **Dashboard auth setup:** [`docs/webauth.md`](docs/webauth.md)

## Quick start

An app is a `Config` plus handlers. This is a complete reply bot:

```go
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/lizozom/botkit/bot"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	b, err := bot.New(bot.Config{
		SessionDBPath: "whatsapp_session.db",
		BotPhone:      os.Getenv("BOT_PHONE"),          // for manual pairing only
		ManagedGroups: []string{"12036...@g.us"},       // fail-closed whitelist
		OpsAddr:       ":8080",                          // private pairing API
		OpsToken:      os.Getenv("PAIR_TOKEN"),
	})
	if err != nil {
		panic(err)
	}

	// Reply in a managed group. Reactive + humanized (typing + jitter);
	// there is no way to send un-prompted — see SPEC §7.
	b.OnGroupMessage(func(ctx context.Context, msg bot.InboundMessage) error {
		if msg.Text == "ping" {
			return msg.Reply(ctx, "pong 🏓")
		}
		return nil
	})

	// DMs, only from people already in a managed group (fail-closed).
	// Omit this call entirely to ignore DMs.
	b.OnDirectMessage(bot.DMsFromMembers, func(ctx context.Context, msg bot.InboundMessage) error {
		return msg.Reply(ctx, "talk to me in the group 🙂")
	})

	if err := b.Run(ctx); err != nil { // connects, dispatches, blocks
		panic(err)
	}
}
```

**Pairing is manual** (the bot never pairs itself). First run, over the private ops port:

```bash
curl -X POST -H "Authorization: Bearer $PAIR_TOKEN" http://localhost:8080/pair
# enter the returned code: WhatsApp → Linked Devices → Link with phone number
curl -H "Authorization: Bearer $PAIR_TOKEN" http://localhost:8080/groups   # discover JIDs
```

Handling media (invoices, receipts) — set `AcceptMedia: true`, then:

```go
b.OnGroupMessage(func(ctx context.Context, msg bot.InboundMessage) error {
	if msg.Media != nil { // image | video | audio | document | sticker
		blob, err := msg.Media.Download(ctx) // one path for any kind
		if err != nil {
			return err
		}
		_ = blob // hand to your OCR / LLM / storage
		return msg.Reply(ctx, "got it 📎")
	}
	return nil
})
```

Forwarding a subset of a group's photos to **one** chat you own — a kindergarten
photo filter, say — is the relay tier (`SPEC.md` §7.1). Set `RelayTarget` once;
handlers then choose *whether* to forward, never *where*:

```go
b, _ := bot.New(bot.Config{
	// ...
	AcceptMedia: true,
	RelayTarget: os.Getenv("RELAY_TARGET"), // one JID, fixed for the process
})

b.OnGroupMessage(func(ctx context.Context, msg bot.InboundMessage) error {
	if msg.Kind != bot.KindImage {
		return nil
	}
	blob, err := msg.Media.Download(ctx)
	if err != nil {
		return err
	}
	if !isMyKid(blob) { // your matcher
		return nil
	}
	return msg.Relay(ctx, bot.OutboundMedia{Data: blob, MIME: msg.Media.MIME}, "found your kid 📸")
})
```

`Relay` has no recipient parameter by design — it cannot become a broadcast. It carries
a jittered pause, a per-day cap (`RelayDailyCap`, default 200 → `ErrRelayCapReached`),
and a halt latch that closes the relay on the first `ErrBotWide` until reconnect.

Scheduled jobs are available via `OnSchedule` (join-request gatekeeper, audits,
syncs) — `Every` / `EveryJittered` / `HourlyAt` / `DailyAt` / `WeeklyAt`, jittered +
staggered + connected-gated. The wall-clock kinds (hourly, daily, weekly) fire once
per period even across restarts, and with `CatchUp` they make up a run that was
missed (bot offline) or failed:

```go
b.OnSchedule("gatekeeper", schedule.EveryJittered(5*time.Minute, 2*time.Minute), sweepFn)
b.OnSchedule("sync", schedule.HourlyAt(15), syncFn)                    // every hour at :15
b.OnSchedule("digest", schedule.DailyAt(9, "Asia/Jerusalem"), digestFn)
b.OnSchedule("audit", schedule.WeeklyAt(time.Sunday, 9, "Asia/Jerusalem").CatchUp(24*time.Hour), auditFn)
```

Pairing never happens automatically. Register `OnPairingLost` to alert a human the
moment the session has no usable pairing (never paired at boot, or logged out
later), and call `AllGroups` to discover every joined group's name/admin
status/community linkage (not just the managed whitelist):

```go
b.OnPairingLost(func(reason string) {
	notifyAdmin("bot needs pairing (%s)", reason)
})
```

`OnJoinedGroup` fires when the number joins or is added to a group — any group,
since a new one can't be on the whitelist yet — with the JID you'd add to
`ManagedGroups`:

```go
b.OnJoinedGroup(func(ctx context.Context, g transport.JoinedGroup) {
	notifyAdmin("bot was added to %q (%s)", g.Name, g.JID)
})
```

The membership-gated dashboard login (`webauth`) is done: a member types
`dashboard` in the group, the bot replies with a single-use magic link, and the
dashboard is gated on live group membership — no signup, no passwords, no DM.
See [`docs/webauth.md`](docs/webauth.md) to set it up, and
[`examples/webauth-dev`](examples/webauth-dev) to try the whole flow without
pairing a WhatsApp number.

```go
b.OnGroupMessage(func(ctx context.Context, msg bot.InboundMessage) error {
	if strings.EqualFold(msg.Text, "dashboard") {
		link, err := b.WebAuth().MintLink(ctx, msg.GroupJID, msg.SenderJID)
		if err != nil {
			return err
		}
		return msg.Reply(ctx, "Dashboard (15 min): "+link)
	}
	return nil
})
```

See [`docs/examples.md`](docs/examples.md) for the full envelope, DM policies,
and the AMIT gatekeeper shape.

## Status

All packages implemented.

| Package | Purpose | State |
|---|---|---|
| `redact` | one-way PII hashing for logs | ✅ done |
| `telemetry` | OTLP-logs bootstrap (`Init`) | ✅ done |
| `identity` | phone canonicalization (`Normalize`) | ✅ done; LID resolution lives in `transport` |
| `transport` | whatsmeow connect/session/pair/lifecycle | ✅ done (Phase 1) |
| `pairing` | manual pair flow + ops API (`/pair`,`/status`,`/groups`) | ✅ done (Phase 1) |
| `store` | session-DB open + metadata KV | ✅ done (`OpenSQLite`, `KV`) |
| `bot` | orchestrator, `OnGroupMessage`/`OnDirectMessage`, envelope | ✅ done (Phase 2) |
| `send` | `Reply`/`Relay` error taxonomy (`ErrBotWide`/`ErrPeerUnreachable`) | ✅ done (Phase 2) |
| `gate` | fail-closed group whitelist | ✅ done (Phase 2) |
| `schedule` | job kernel (jitter, daily idempotency) | ✅ done (Phase 3a) |
| `webauth` | membership-gated dashboard auth ([setup](docs/webauth.md)) | ✅ done (Phase 3b) |

**Demo:** `cmd/hello` — a real reply bot in ~90 lines. Connects to WhatsApp
(manual pairing), replies `pong` to `ping` in a managed group, and nudges
member DMs back to the group. See `cmd/hello/.env.example`.

**Auth harness:** `examples/webauth-dev` — the dashboard-login flow end to end
against a fake group, so it can be exercised without pairing a number.

## Develop

```bash
go build ./...
go test ./...
```
