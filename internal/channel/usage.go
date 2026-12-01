package channel

// Usage is what one channel holds against its limits (G1b item 2). It is
// read-only. Stub for the red commit.
type Usage struct {
	LogBytes  int64
	LogMax    int64
	BlobBytes int64
	BlobMax   int64
	Blobs     int
	BlobsMax  int
}

// Usage reports a channel's usage. Stub.
func (s *Store) Usage(owner, chatID string) (Usage, error) { return Usage{}, nil }
