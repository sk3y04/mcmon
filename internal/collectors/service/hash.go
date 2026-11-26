package service

import (
	"hash/fnv"

	"github.com/example/mcmon/internal/models"
)

// ServiceID derives the stable uint64 id of a unit: FNV-1a 64 over
// scope + "\x00" + unit object path (spec 1.12 step 4, `[D]` for ahash).
func ServiceID(scope models.ServiceScope, objectPath string) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(scope))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(objectPath))
	return h.Sum64()
}
