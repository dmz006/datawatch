//go:build !linux

// Without /proc a folder's holders cannot be listed: always unknown, so held.

package autonomous

func cacheFolderLiveness(path string) (held, known bool) {
	_ = path
	return false, false
}
