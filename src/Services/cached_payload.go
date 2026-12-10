package Services

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// CachedPayload is a response body kept in memory together with its gzip form and ETag, for
// public files every page load asks for (runtime templates, locales, translations).
type CachedPayload struct {
	Body    []byte
	Gzipped []byte
	ETag    string
}

// NewCachedPayload compresses body and computes its ETag.
func NewCachedPayload(body []byte) (*CachedPayload, error) {
	var gz bytes.Buffer
	w, err := gzip.NewWriterLevel(&gz, gzip.BestCompression)
	if err != nil {
		return nil, fmt.Errorf("creating gzip writer: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return nil, fmt.Errorf("compressing payload: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("compressing payload: %w", err)
	}
	sum := sha256.Sum256(body)
	return &CachedPayload{Body: body, Gzipped: gz.Bytes(), ETag: `"` + hex.EncodeToString(sum[:16]) + `"`}, nil
}
