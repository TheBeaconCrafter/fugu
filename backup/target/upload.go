package target

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"
)

// Source opens the archive to upload. It is called once per attempt and returns the stream and
// its size (-1 if unknown).
type Source func(ctx context.Context) (io.ReadCloser, int64, error)

// UploadOptions controls Upload.
type UploadOptions struct {
	// Attempts is the number of tries (default 3).
	Attempts int
	// Backoff is the wait before the second attempt; it doubles for every further attempt
	// (default 5s).
	Backoff time.Duration
	// ExpectedSha256, if set, must match the hash of the bytes read from the source (detects
	// corruption between the producer of the archive and the panel).
	ExpectedSha256 string
	// VerifyChecksum downloads the stored object again after the upload and compares its hash.
	// Without it only the stored size is compared.
	VerifyChecksum bool
	// Validate, if set, reads the same bytes as the upload (e.g. to check that a tar.gz archive
	// is complete) and fails the attempt when it returns an error.
	Validate func(io.Reader) error
	// OnRetry is called before every retry with the error of the failed attempt.
	OnRetry func(attempt int, err error)
}

// UploadResult describes a finished upload.
type UploadResult struct {
	Size     int64
	Sha256   string
	Attempts int
	// ChecksumVerified is set when the stored object was downloaded again and its hash matched.
	ChecksumVerified bool
}

// ErrVerifyFailed is returned when the stored object does not match what was uploaded.
var ErrVerifyFailed = errors.New("verification of the stored backup failed")

// Upload streams the source to key, verifies the stored object and retries failed attempts.
// A failed attempt never leaves the object behind.
func Upload(ctx context.Context, t Target, key string, open Source, opts UploadOptions) (UploadResult, error) {
	if opts.Attempts <= 0 {
		opts.Attempts = 3
	}
	if opts.Backoff <= 0 {
		opts.Backoff = 5 * time.Second
	}
	if _, err := CleanKey(key, false); err != nil {
		return UploadResult{}, err
	}

	var lastErr error
	wait := opts.Backoff
	for attempt := 1; attempt <= opts.Attempts; attempt++ {
		if attempt > 1 {
			if opts.OnRetry != nil {
				opts.OnRetry(attempt, lastErr)
			}
			select {
			case <-ctx.Done():
				return UploadResult{Attempts: attempt - 1}, ctx.Err()
			case <-time.After(wait):
			}
			wait *= 2
		}
		res, err := uploadOnce(ctx, t, key, open, opts)
		res.Attempts = attempt
		if err == nil {
			return res, nil
		}
		lastErr = err
		_ = t.Delete(context.WithoutCancel(ctx), key)
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
	}
	return UploadResult{Attempts: opts.Attempts}, fmt.Errorf("upload failed after %d attempts: %w", opts.Attempts, lastErr)
}

type countingWriter struct{ n int64 }

func (c *countingWriter) Write(p []byte) (int, error) {
	c.n += int64(len(p))
	return len(p), nil
}

func uploadOnce(ctx context.Context, t Target, key string, open Source, opts UploadOptions) (UploadResult, error) {
	src, size, err := open(ctx)
	if err != nil {
		return UploadResult{}, err
	}
	defer src.Close()

	h := sha256.New()
	counter := &countingWriter{}
	writers := []io.Writer{h, counter}

	var validateDone chan error
	var pw *io.PipeWriter
	if opts.Validate != nil {
		var pr *io.PipeReader
		pr, pw = io.Pipe()
		writers = append(writers, pw)
		validateDone = make(chan error, 1)
		go func() {
			verr := opts.Validate(pr)
			// keep the pipe flowing if the validator stopped early
			_, _ = io.Copy(io.Discard, pr)
			validateDone <- verr
		}()
	}

	reader := io.TeeReader(src, io.MultiWriter(writers...))
	putErr := t.Put(ctx, key, reader, size)
	if pw != nil {
		if putErr != nil {
			_ = pw.CloseWithError(putErr)
		} else {
			_ = pw.Close()
		}
	}
	var validateErr error
	if validateDone != nil {
		validateErr = <-validateDone
	}
	if putErr != nil {
		return UploadResult{}, putErr
	}
	if validateErr != nil {
		return UploadResult{}, fmt.Errorf("archive validation failed: %w", validateErr)
	}

	res := UploadResult{Size: counter.n, Sha256: hex.EncodeToString(h.Sum(nil))}
	if size >= 0 && counter.n != size {
		return res, fmt.Errorf("%w: read %d bytes, source announced %d", ErrVerifyFailed, counter.n, size)
	}
	if opts.ExpectedSha256 != "" && opts.ExpectedSha256 != res.Sha256 {
		return res, fmt.Errorf("%w: source checksum mismatch", ErrVerifyFailed)
	}
	if err = Verify(ctx, t, key, res.Size, res.Sha256, opts.VerifyChecksum); err != nil {
		return res, err
	}
	res.ChecksumVerified = opts.VerifyChecksum
	return res, nil
}

// Verify checks the stored object's size and, with checksum set, its sha256.
func Verify(ctx context.Context, t Target, key string, size int64, sha string, checksum bool) error {
	obj, err := t.Stat(ctx, key)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrVerifyFailed, err)
	}
	if obj.Size >= 0 && obj.Size != size {
		return fmt.Errorf("%w: stored size %d, expected %d", ErrVerifyFailed, obj.Size, size)
	}
	if !checksum {
		return nil
	}
	r, _, err := t.Get(ctx, key)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrVerifyFailed, err)
	}
	defer r.Close()
	h := sha256.New()
	n, err := io.Copy(h, r)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrVerifyFailed, err)
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != sha {
		return fmt.Errorf("%w: checksum mismatch", ErrVerifyFailed)
	}
	return nil
}
