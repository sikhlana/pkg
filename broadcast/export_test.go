package broadcast

import "time"

// HeartbeatTopic is the reserved heartbeat topic.
const HeartbeatTopic = heartbeatTopic

// FrameFields are a frame's fields, for round-trip tests.
type FrameFields struct {
	Topic       string
	Origin      string
	ContentType string
	Metadata    map[string]string
	Body        []byte
}

// RoundTrip frames f and unframes the result.
func RoundTrip(f FrameFields) (FrameFields, error) {
	b, err := message{
		topic:       f.Topic,
		origin:      f.Origin,
		contentType: f.ContentType,
		metadata:    f.Metadata,
		body:        f.Body,
	}.frame()
	if err != nil {
		return FrameFields{}, err
	}

	return Unframe(b)
}

// Unframe decodes b the way a receiving replica does.
func Unframe(b []byte) (FrameFields, error) {
	m, err := unframe(b)
	if err != nil {
		return FrameFields{}, err
	}

	return FrameFields{
		Topic:       m.topic,
		Origin:      m.origin,
		ContentType: m.contentType,
		Metadata:    m.metadata,
		Body:        m.body,
	}, nil
}

// Resolved returns s's queue size, heartbeat interval and heartbeat timeout with their defaults applied.
func Resolved(s Settings) (int, time.Duration, time.Duration) {
	return s.queueSize(), s.heartbeatInterval(), s.heartbeatTimeout()
}

// SetClock replaces r's monotonic clock with elapsed and its heartbeat ticker with ticks. Call it before r serves.
func SetClock(r *Receiver, elapsed func() time.Duration, ticks <-chan time.Time) {
	r.elapsed = elapsed
	r.tick = func(time.Duration) (<-chan time.Time, func()) { return ticks, func() {} }
}
