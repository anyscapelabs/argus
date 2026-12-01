package provider

import "time"

type HTTPError struct {
	Status    int
	Retryable bool
	Msg       string
}

func (e *HTTPError) Error() string {
	if e.Status != 0 {
		return "http " + itoa(e.Status) + ": " + e.Msg
	}
	return e.Msg
}

func retryable(err error) bool {
	if he, ok := err.(*HTTPError); ok {
		return he.Retryable
	}
	return true
}

func backoff(attempt int) time.Duration {
	d := time.Duration(attempt*attempt) * 250 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		b[pos] = '-'
	}
	return string(b[pos:])
}
