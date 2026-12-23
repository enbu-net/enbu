package repository

import (
	"bytes"
	"crypto/sha512"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func BenchmarkPublishManagementPages(b *testing.B) {
	for _, size := range []int{artifact.MaxFrameBytes + 1, 4 * artifact.MaxFrameBytes, 16 * artifact.MaxFrameBytes} {
		for _, fresh := range []bool{false, true} {
			b.Run(fmt.Sprintf("%d/fresh=%t", size, fresh), func(b *testing.B) {
				frame := bytes.Repeat([]byte{1}, size)
				for i := 0; i < len(frame); i += artifact.MaxFrameBytes {
					frame[i] = byte(i / artifact.MaxFrameBytes)
				}
				id := sha512.Sum384(statementRoot(frame))
				st := storagetest.NewMemory()
				if !fresh {
					if err := publishManagement(b.Context(), st, storage.ArtifactControl, id, frame); err != nil {
						b.Fatal(err)
					}
				}
				b.SetBytes(int64(size))
				b.ReportAllocs()
				for b.Loop() {
					if fresh {
						st = storagetest.NewMemory()
					}
					if err := publishManagement(b.Context(), st, storage.ArtifactControl, id, frame); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
