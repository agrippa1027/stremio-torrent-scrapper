package stremio

import (
	"crypto/rand"
	"sync"
	"time"

	"scrapper/internal/torbox"
)

type streamResponse struct {
	Streams []videoStream `json:"streams"`
}

type videoStream struct {
	Name          string        `json:"name"`
	Description   string        `json:"description"`
	URL           string        `json:"url"`
	BehaviorHints behaviorHints `json:"behaviorHints"`
}

type behaviorHints struct {
	NotWebReady bool   `json:"notWebReady"`
	VideoSize   uint64 `json:"videoSize,omitempty"`
}

// A player may request the same link more than once. Keep a bounded set of
// opaque references, never a client-supplied magnet or TorBox credential.
type playbackLinks struct {
	mu      sync.Mutex
	byToken map[string]playbackLink
	order   [4096]string
	next    int
}

type playbackLink struct {
	playback torbox.Playback
	expires  time.Time
}

func (l *playbackLinks) add(p torbox.Playback) string {
	token := rand.Text()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.byToken == nil {
		l.byToken = make(map[string]playbackLink)
	}
	delete(l.byToken, l.order[l.next])
	l.order[l.next] = token
	l.next = (l.next + 1) % len(l.order)
	l.byToken[token] = playbackLink{playback: p, expires: time.Now().Add(6 * time.Hour)}
	return token
}

func (l *playbackLinks) get(token string) (torbox.Playback, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	link, ok := l.byToken[token]
	return link.playback, ok && time.Now().Before(link.expires)
}
