package main

import (
	"archive/zip"
	"fmt"
	"math"
)

// GTFS zip entry validation (size and compression-ratio limits).

func exceedsCompressionRatio(uncompressed, compressed, maxRatio, minBytes uint64) bool {
	if maxRatio == 0 || uncompressed <= minBytes {
		return false
	}
	if compressed == 0 {
		return true
	}
	if compressed >= uncompressed {
		return false
	}
	if compressed > math.MaxUint64/maxRatio {
		return false
	}
	return uncompressed > compressed*maxRatio
}

func validateGTFSZipEntries(limits gtfsZipLimits, files ...*zip.File) error {
	seen := make(map[*zip.File]struct{}, len(files))
	var total uint64
	maxEntry := uint64(limits.maxEntryBytes)
	maxTotal := uint64(limits.maxTotalBytes)
	for _, zf := range files {
		if zf == nil {
			continue
		}
		if _, dup := seen[zf]; dup {
			continue
		}
		seen[zf] = struct{}{}
		u := zf.UncompressedSize64
		c := zf.CompressedSize64
		if u > maxEntry {
			return fmt.Errorf("%s: uncompressed size %d exceeds limit of %d bytes", zf.Name, u, limits.maxEntryBytes)
		}
		if exceedsCompressionRatio(u, c, limits.maxRatio, limits.ratioMinBytes) {
			return fmt.Errorf("%s: compression ratio exceeds limit of %dx (uncompressed=%d, compressed=%d)", zf.Name, limits.maxRatio, u, c)
		}
		if u > maxTotal-total {
			return fmt.Errorf("%s: total uncompressed archive size exceeds limit of %d bytes", zf.Name, limits.maxTotalBytes)
		}
		total += u
	}
	return nil
}
