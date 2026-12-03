package Browser

// Screencast is the live view the handover card shows while the user is
// driving: JPEG frames straight from Chrome's Page.startScreencast, not a
// screenshot loop. It is deliberately tied to a Page, because another tab may
// be the one moving.

import (
	"context"
	"sync"
)

const (
	mPageStartScreencast = "Page.startScreencast"
	mPageStopScreencast  = "Page.stopScreencast"
	mPageScreencastAck   = "Page.screencastFrameAck"
)

// Screencast starts streaming the page and returns a stop function. onFrame
// receives base64 JPEG data. Frames are acknowledged so Chrome does not pause
// the stream waiting for the consumer.
func (p *Page) Screencast(ctx context.Context, maxWidth, quality int, onFrame func(string)) (func(), error) {
	frames, remove := p.session.On("Page.screencastFrame")
	params := map[string]any{
		"format":        "jpeg",
		"quality":       quality,
		"maxWidth":      maxWidth,
		"everyNthFrame": 1,
	}
	if _, err := p.session.Call(ctx, mPageStartScreencast, params); err != nil {
		remove()
		return nil, err
	}
	done := make(chan struct{})
	var once sync.Once
	stop := func() {
		once.Do(func() {
			close(done)
			remove()
			// Stopping must not inherit a cancelled caller context, or the
			// stream stays on inside Chrome after the card is gone.
			stopCtx, cancel := context.WithTimeout(context.Background(), shortCallTimeout)
			defer cancel()
			_, _ = p.session.Call(stopCtx, mPageStopScreencast, nil)
		})
	}
	go func() {
		for {
			select {
			case <-done:
				return
			case frame, ok := <-frames:
				if !ok {
					return
				}
				if sid, ok := frame["sessionId"].(float64); ok {
					ackCtx, cancel := context.WithTimeout(context.Background(), shortCallTimeout)
					_, _ = p.session.Call(ackCtx, mPageScreencastAck, map[string]any{"sessionId": int64(sid)})
					cancel()
				}
				if data, ok := frame["data"].(string); ok && data != "" {
					onFrame(data)
				}
			}
		}
	}()
	return stop, nil
}

// Screencast starts a stream for whichever tab the agent last used.
func (s *Service) Screencast(ctx context.Context, maxWidth, quality int, onFrame func(string)) (func(), error) {
	s.mu.Lock()
	page := s.activePageLocked()
	live := s.instance != nil && s.instance.running() && s.instance.client.alive()
	s.mu.Unlock()
	if !live {
		return nil, errScreencastIdle
	}
	if page == nil {
		return nil, errScreencastNoPage
	}
	return page.Screencast(ctx, maxWidth, quality, onFrame)
}

var (
	errScreencastIdle   = screencastError("browser: nothing is open")
	errScreencastNoPage = screencastError("browser: there is no page to show")
)

type screencastError string

func (e screencastError) Error() string { return string(e) }
