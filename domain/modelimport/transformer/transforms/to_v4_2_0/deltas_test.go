// Copyright 2026 Canonical Ltd.
// Licensed under the AGPLv3, see LICENCE file for details.

package to_v4_2_0

import (
	"testing"
	"time"

	"github.com/juju/tc"

	"github.com/juju/juju/domain/export/types/v4_1_0"
	"github.com/juju/juju/domain/export/types/v4_2_0"
)

type deltasSuite struct{}

func TestDeltasSuite(t *testing.T) {
	tc.Run(t, &deltasSuite{})
}

// TestCharmLeavesInsertionOrderZero verifies that charms exported from a 4.1.0
// model, which has no insertion order column, keep every other field and get
// the default insertion order.
func (s *deltasSuite) TestCharmLeavesInsertionOrderZero(c *tc.C) {
	createTime := time.Date(2026, 1, 2, 3, 4, 5, 6000000, time.UTC)
	src := []v4_1_0.Charm{{
		UUID:            "charm-uuid",
		ArchivePath:     new("archive"),
		ObjectStoreUUID: new("object-store-uuid"),
		Available:       new(true),
		Version:         new("deadbeef"),
		LxdProfile:      new("{}"),
		SourceID:        1,
		Revision:        42,
		ArchitectureID:  new(int64(1)),
		ReferenceName:   "ubuntu",
		CreateTime:      createTime,
	}}

	got, err := deltas{}.Charm(c.Context(), src, nil)
	c.Assert(err, tc.ErrorIsNil)
	c.Check(got, tc.DeepEquals, []v4_2_0.Charm{{
		UUID:            "charm-uuid",
		ArchivePath:     new("archive"),
		ObjectStoreUUID: new("object-store-uuid"),
		Available:       new(true),
		Version:         new("deadbeef"),
		LxdProfile:      new("{}"),
		SourceID:        1,
		Revision:        42,
		ArchitectureID:  new(int64(1)),
		ReferenceName:   "ubuntu",
		CreateTime:      createTime,
		InsertionOrder:  0,
	}})
}
