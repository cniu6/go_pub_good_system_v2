package storager

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestMergePartFile(t *testing.T) {
	for _, chunks := range []int{1, 3, 12} {
		t.Run(fmt.Sprintf("%d_parts", chunks), func(t *testing.T) {
			tmpDir := t.TempDir()
			dstPath := filepath.Join(t.TempDir(), "merged.bin")
			var want []byte
			for part := 1; part <= chunks; part++ {
				// 每片内容不同，最后一片更短，同时覆盖两位数分片的排序。
				size := 1024
				if part == chunks {
					size = 17
				}
				data := bytes.Repeat([]byte{byte(part)}, size)
				want = append(want, data...)
				if err := os.WriteFile(filepath.Join(tmpDir, fmt.Sprint(part)), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := MergePartFile(tmpDir, dstPath); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(dstPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("merged content mismatch: got %d bytes, want %d", len(got), len(want))
			}
		})
	}
}
