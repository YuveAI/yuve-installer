package installer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	parallelSegments = 6
	segmentMinSize   = 4 << 20
)

// downloadParallel fetches url into dest using several HTTP range requests at
// once when the server supports ranges and the size is known. It falls back to
// a single stream otherwise. progress receives (bytesDone, totalBytes).
func (m *Manager) downloadParallel(ctx context.Context, url, dest string, size int64, progress func(done, total int64)) error {
	if size < segmentMinSize {
		return m.download(ctx, url, dest, size, progress)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	req.Header.Set("Range", "bytes=0-0")
	resp, err := m.Client.Do(req)
	if err != nil {
		return m.download(ctx, url, dest, size, progress)
	}
	cr := resp.Header.Get("Content-Range")
	resp.Body.Close()
	total := size
	if resp.StatusCode != http.StatusPartialContent || !strings.Contains(cr, "/") {
		return m.download(ctx, url, dest, size, progress)
	}
	if i := strings.LastIndex(cr, "/"); i >= 0 {
		if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil && n > 0 {
			total = n
		}
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o644)
	if err != nil {
		return err
	}
	if err := f.Truncate(total); err != nil {
		f.Close()
		return err
	}
	var done atomic.Int64
	pctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopProgress := make(chan struct{})
	var progWG sync.WaitGroup
	if progress != nil {
		progress(0, total)
		progWG.Add(1)
		go func() {
			defer progWG.Done()
			tk := time.NewTicker(100 * time.Millisecond)
			defer tk.Stop()
			for {
				select {
				case <-stopProgress:
					return
				case <-tk.C:
					progress(done.Load(), total)
				}
			}
		}()
	}
	segSize := (total + parallelSegments - 1) / parallelSegments
	var wg sync.WaitGroup
	errs := make([]error, parallelSegments)
	for i := 0; i < parallelSegments; i++ {
		start := int64(i) * segSize
		end := start + segSize - 1
		if end >= total {
			end = total - 1
		}
		if start > end {
			continue
		}
		wg.Add(1)
		go func(i int, start, end int64) {
			defer wg.Done()
			errs[i] = m.fetchRange(pctx, url, f, start, end, &done)
			if errs[i] != nil {
				cancel()
			}
		}(i, start, end)
	}
	wg.Wait()
	close(stopProgress)
	progWG.Wait()
	cerr := f.Close()
	for _, e := range errs {
		if e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			_ = os.Remove(dest)
			return m.download(ctx, url, dest, size, progress)
		}
	}
	if cerr != nil {
		return cerr
	}
	if done.Load() != total {
		_ = os.Remove(dest)
		return m.download(ctx, url, dest, size, progress)
	}
	if progress != nil {
		progress(total, total)
	}
	return nil
}

func (m *Manager) fetchRange(ctx context.Context, url string, f *os.File, start, end int64, done *atomic.Int64) error {
	var lastErr error
	pos := start
	for attempt := 0; attempt < 3; attempt++ {
		if pos > end {
			return nil
		}
		err := m.fetchRangeOnce(ctx, url, f, &pos, end, done)
		if err == nil {
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return ctx.Err()
		}
		time.Sleep(time.Duration(attempt+1) * 500 * time.Millisecond)
	}
	return lastErr
}

func (m *Manager) fetchRangeOnce(ctx context.Context, url string, f *os.File, pos *int64, end int64, done *atomic.Int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "YuveLauncher")
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", *pos, end))
	resp, err := m.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return fmt.Errorf("range HTTP %d", resp.StatusCode)
	}
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if *pos+int64(n) > end+1 {
				n = int(end + 1 - *pos)
			}
			if _, werr := f.WriteAt(buf[:n], *pos); werr != nil {
				return werr
			}
			*pos += int64(n)
			done.Add(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if *pos <= end {
		return fmt.Errorf("range ended early at %d of %d", *pos, end)
	}
	return nil
}
