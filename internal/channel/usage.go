package channel

import (
	"errors"
	"os"
	"path/filepath"
)

// Usage is what one channel holds against its limits. Every field is read
// from the disk, so it is exact after a restart as well.
type Usage struct {
	LogBytes  int64 // size of the comments log
	LogMax    int64 // the store's MaxLogBytes
	BlobBytes int64 // bytes of the channel's blobs; a blob is counted once
	BlobMax   int64 // the store's MaxBlobBytes
	Blobs     int   // number of blobs
	BlobsMax  int   // the store's MaxBlobsPerChannel
}

// Usage reports a channel's usage. It changes nothing on disk or in memory.
// A channel whose blobs directory has not been made yet has no blobs.
func (s *Store) Usage(owner, chatID string) (Usage, error) {
	if !validOwner(owner) || !validChat(chatID) {
		return Usage{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.usable(); err != nil {
		return Usage{}, err
	}
	if err := s.scan(); err != nil {
		return Usage{}, err
	}
	ch, err := s.chatFor(owner, chatID)
	if err != nil {
		return Usage{}, err
	}
	logInfo, err := lstatPath(filepath.Join(ch.dir, commentsName))
	if err != nil {
		return Usage{}, err
	}
	blobs, used, err := blobUsage(filepath.Join(ch.dir, blobsName))
	if errors.Is(err, os.ErrNotExist) {
		blobs, used, err = 0, 0, nil
	}
	if err != nil {
		return Usage{}, err
	}
	return Usage{
		LogBytes:  logInfo.Size(),
		LogMax:    s.opts.MaxLogBytes,
		BlobBytes: used,
		BlobMax:   s.opts.MaxBlobBytes,
		Blobs:     blobs,
		BlobsMax:  s.opts.MaxBlobsPerChannel,
	}, nil
}
