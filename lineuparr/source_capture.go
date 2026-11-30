package lineuparr

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path/filepath"
	"time"
)

// SourceCapture is an opaque immutable copy of the source bytes used by one
// successful draft. It is process-local and is never serialized or fetched by
// BuildCaptured. Current durable decisions are still overlaid by the normal Build.
type SourceCapture struct {
	sources    []remoteSource
	additional []SourceStatus
}

func captureSources(sources []remoteSource, additional []SourceStatus) *SourceCapture {
	capture := &SourceCapture{sources: append([]remoteSource(nil), sources...)}
	for i := range capture.sources {
		capture.sources[i].Data = append([]byte(nil), capture.sources[i].Data...)
	}
	bytes, _ := json.Marshal(additional)
	_ = json.Unmarshal(bytes, &capture.additional)
	return capture
}
func (s *Service) BuildCaptured(ctx context.Context, lineup LineupContext, inputs []InputChannel, capture *SourceCapture) (*Draft, error) {
	if capture == nil {
		return nil, errors.New("successful source capture required")
	}
	// Isolate metadata which normal source-status consolidation enriches. Source
	// response bytes remain immutable and are only read by the existing parsers.
	bytes, _ := json.Marshal(capture.additional)
	_ = json.Unmarshal(bytes, &lineup.AdditionalSources)
	lineup.capturedSources = capture
	return s.Build(ctx, lineup, inputs)
}

// BuildFromCachedSources is the read-only counterpart to Build for publishing
// guide presentation. It uses the same configured source ordering and existing
// caches only; a missing cache cannot start a provider HTTP request.
func (s *Service) BuildFromCachedSources(ctx context.Context, lineup LineupContext, inputs []InputChannel) (*Draft, error) {
	sources := s.sourceURLs(lineup)
	cached := make([]remoteSource, 0, len(sources))
	for _, source := range sources {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		parsed, err := url.Parse(source.URL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" {
			continue
		}
		data, modified, err := readSourceCache(filepath.Join(s.options.CacheDir, shortHash(source.URL)+".json"))
		if err == nil && time.Since(modified) < sourceCacheMaxAge {
			source.Data, source.Status = data, "cached"
			source.Message = "Using a fresh local source copy for guide presentation"
			cached = append(cached, source)
		}
	}
	return s.BuildCaptured(ctx, lineup, inputs, captureSources(cached, lineup.AdditionalSources))
}
