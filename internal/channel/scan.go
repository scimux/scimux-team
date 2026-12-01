package channel

import (
	"errors"
	"os"
	"path/filepath"
)

// ChatBytes is one chat found on disk by ScanChats.
type ChatBytes struct {
	Owner string
	Chat  string
	Bytes int64 // the mirror and comments logs and the stored blobs
}

// ScanChats lists the chats under a channels root, which is <state>/<dir>/channels
// for a store opened on <state>/<dir>. It reads only: it takes no lock, opens no
// store and writes nothing, so it is safe while a server holds the directory. A
// directory without channel.json is not a chat, and neither is a file. A missing
// root has no chats.
func ScanChats(root string) ([]ChatBytes, error) {
	owners, err := readDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []ChatBytes
	for _, owner := range owners {
		if !owner.IsDir() {
			continue
		}
		chats, err := readDir(filepath.Join(root, owner.Name()))
		if err != nil {
			return nil, err
		}
		for _, chat := range chats {
			dir := filepath.Join(root, owner.Name(), chat.Name())
			if !chat.IsDir() {
				continue
			}
			if _, err := lstatPath(filepath.Join(dir, metaName)); err != nil {
				continue
			}
			size, err := chatBytes(dir)
			if err != nil {
				return nil, err
			}
			out = append(out, ChatBytes{Owner: owner.Name(), Chat: chat.Name(), Bytes: size})
		}
	}
	return out, nil
}

// chatBytes sums the two logs and the stored blobs of one chat directory.
func chatBytes(dir string) (int64, error) {
	var total int64
	for _, name := range []string{mirrorName, commentsName} {
		info, err := lstatPath(filepath.Join(dir, name))
		if err != nil {
			return 0, err
		}
		total += info.Size()
	}
	_, used, err := blobUsage(filepath.Join(dir, blobsName))
	if errors.Is(err, os.ErrNotExist) {
		return total, nil
	}
	if err != nil {
		return 0, err
	}
	return total + used, nil
}
