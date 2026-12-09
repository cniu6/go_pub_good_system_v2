package storager

import (
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestMergePartFile(t *testing.T) {
	srcFile, err := os.Open("1.zip")
	if os.IsNotExist(err) {
		t.Skip("requires the optional 1.zip multipart fixture")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer srcFile.Close()

	fileInfo, err := srcFile.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if fileInfo.Size() == 0 {
		t.Skip("multipart fixture is empty")
	}

	hash := md5.New()
	if _, err = io.Copy(hash, srcFile); err != nil {
		t.Fatal(err)
	}
	fileHash := fmt.Sprintf("%x", hash.Sum(nil))

	tmpDir := t.TempDir()
	dstPath := filepath.Join(t.TempDir(), "2.zip")
	const singleSize = int64(1024 * 1024 * 100)
	chunks := int(fileInfo.Size() / singleSize)
	if fileInfo.Size()%singleSize != 0 {
		chunks++
	}
	if _, err = srcFile.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	for j := 0; j < chunks; j++ {
		partSize := singleSize
		if j == chunks-1 {
			partSize = fileInfo.Size() - int64(j)*singleSize
		}
		partData := make([]byte, partSize)
		if _, err = io.ReadFull(srcFile, partData); err != nil {
			t.Fatal(err)
		}
		partPath := filepath.Join(tmpDir, fmt.Sprintf("%d", j+1))
		if err = os.WriteFile(partPath, partData, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if err = MergePartFile(tmpDir, dstPath); err != nil {
		t.Fatal(err)
	}

	f2, err := os.Open(dstPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f2.Close()
	hash2 := md5.New()
	if _, err = io.Copy(hash2, f2); err != nil {
		t.Fatal(err)
	}
	fileHash2 := fmt.Sprintf("%x", hash2.Sum(nil))
	if fileHash != fileHash2 {
		t.Fatalf("hash mismatch: source=%s merged=%s", fileHash, fileHash2)
	}
}
