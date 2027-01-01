package labcall

import (
	"context"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
)

// opusSilence is a valid Opus TOC-only silence frame (config 31, 20 ms).
var opusSilence = []byte{0xf8, 0xff, 0xfe}

func newSilentTrack() (*webrtc.TrackLocalStaticSample, error) {
	return webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus},
		"audio",
		"turnvpn",
	)
}

// pumpSilence writes Opus silence until ctx ends so the remote peer sees a live
// audio track (and the browser UI draws a participant tile).
func pumpSilence(ctx context.Context, track *webrtc.TrackLocalStaticSample) {
	if track == nil {
		return
	}
	t := time.NewTicker(20 * time.Millisecond)
	defer t.Stop()
	sample := media.Sample{Data: opusSilence, Duration: 20 * time.Millisecond}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = track.WriteSample(sample)
		}
	}
}
