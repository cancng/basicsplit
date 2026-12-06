package main

import (
	"bufio"
	"context"
	"errors"
	"log"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

const (
	// a first dial attempt that gets nothing at all back from the peer for
	// this long means the tunnel, not the site, is the problem
	firstDialTimeout = 5 * time.Second
	probeTimeout     = 5 * time.Second
	silenceLimit     = 6 * time.Second
	healInterval     = 10 * time.Second

	// size of a WireGuard keepalive; these are never answered
	keepaliveSize = 32
)

// tunnel is the netstack plus a way to recover when the peer stops answering.
// The UDP flow to the server can go dead while a fresh source port works
// fine, so recovering means moving to a new port. The peer just
// roams, so connections can continue unless the remote side gave up on them.
type tunnel struct {
	*netstack.Net
	dev   *device.Device
	probe string // address inside the tunnel, only used to provoke a reply

	mu       sync.Mutex
	lastHeal time.Time
}

// counters returns the bytes sent to and received from the peers.
func (t *tunnel) counters() (tx, rx uint64, err error) {
	s, err := t.dev.IpcGet()
	if err != nil {
		return 0, 0, err
	}
	sc := bufio.NewScanner(strings.NewReader(s))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), "=")
		switch k {
		case "tx_bytes":
			n, _ := strconv.ParseUint(v, 10, 64)
			tx += n
		case "rx_bytes":
			n, _ := strconv.ParseUint(v, 10, 64)
			rx += n
		}
	}
	return tx, rx, nil
}

// silentSince reports whether nothing was received since rx was sampled.
func (t *tunnel) silentSince(rx uint64) bool {
	_, now, err := t.counters()
	return err == nil && now == rx
}

// heal moves the tunnel to a new random UDP port, at most once per
// healInterval.
func (t *tunnel) heal(why string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if time.Since(t.lastHeal) < healInterval {
		return
	}
	t.lastHeal = time.Now()
	log.Printf("tunnel not answering (%s), moving to a new UDP port", why)
	if err := t.dev.IpcSet("listen_port=0\n"); err != nil {
		log.Printf("could not move to a new port: %v", err)
	}
}

// DialContext dials through the tunnel. If the peer is silent it recovers the
// tunnel and retries once.
func (t *tunnel) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	_, rx, _ := t.counters()
	first, cancel := context.WithTimeout(ctx, firstDialTimeout)
	c, err := t.Net.DialContext(first, network, addr)
	timedOut := first.Err() != nil
	cancel()
	if err == nil || !timedOut || ctx.Err() != nil {
		return c, err
	}
	if t.silentSince(rx) {
		t.heal(addr)
	}
	return t.Net.DialContext(ctx, network, addr)
}

// monitor covers connections that are already open: when data goes out and
// nothing comes back it probes the tunnel and recovers it if needed. It sends
// nothing while the tunnel is idle or answering.
func (t *tunnel) monitor() {
	lastTx, lastRx, _ := t.counters()
	var unanswered time.Time
	for range time.Tick(3 * time.Second) {
		tx, rx, err := t.counters()
		if err != nil {
			continue
		}
		switch {
		case rx != lastRx:
			unanswered = time.Time{}
		case tx-lastTx > keepaliveSize && unanswered.IsZero():
			unanswered = time.Now()
		}
		lastTx, lastRx = tx, rx
		if unanswered.IsZero() || time.Since(unanswered) < silenceLimit {
			continue
		}
		// Not all data needs an answer, so silence alone proves nothing. Any
		// reply to this probe shows the tunnel is fine.
		ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
		if c, err := t.Net.DialContext(ctx, "tcp", t.probe); err == nil {
			c.Close()
		}
		cancel()
		if t.silentSince(rx) {
			t.heal("probe")
		}
		unanswered = time.Time{}
		lastTx, lastRx, _ = t.counters()
	}
}

// wgLogger sends wireguard-go's messages to our log (its own logger uses
// stdout, which a GUI program doesn't have), keeping only those about trouble.
func wgLogger() *device.Logger {
	return &device.Logger{
		Errorf: func(f string, a ...any) { log.Printf("wg: "+f, a...) },
		Verbosef: func(f string, a ...any) {
			if strings.HasPrefix(f, "Failed to receive") || strings.Contains(f, "giving up") {
				log.Printf("wg: "+f, a...)
			}
		},
	}
}

func logDialError(target string, err error) {
	if errors.Is(err, context.DeadlineExceeded) {
		log.Printf("ERROR   %s: timed out", target)
		return
	}
	log.Printf("ERROR   %s: %v", target, err)
}
