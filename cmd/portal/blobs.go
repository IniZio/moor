package main

import (
	"fmt"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/domain"
)

// readBlobs reads the blob store from PORTAL_BLOBS_*, environment only because two of them are secrets. With none set
// the portal has no store: blobStore is domain.NoBlobs, whose every call says so. With any set, the endpoint, bucket and
// both keys are required, so a half-filled chart value fails at start and not at the first upload.
func (c *config) readBlobs(getenv func(string) string) error {
	c.blobs = blobs.Config{
		Endpoint:  getenv("PORTAL_BLOBS_ENDPOINT"),
		Bucket:    getenv("PORTAL_BLOBS_BUCKET"),
		Region:    getenv("PORTAL_BLOBS_REGION"),
		AccessKey: getenv("PORTAL_BLOBS_ACCESS_KEY"),
		SecretKey: getenv("PORTAL_BLOBS_SECRET_KEY"),
		Prefix:    getenv("PORTAL_BLOBS_PREFIX"),
	}
	if !c.blobs.Set() {
		c.blobStore = domain.NoBlobs{}
		return nil
	}
	for env, val := range map[string]string{
		"PORTAL_BLOBS_ENDPOINT": c.blobs.Endpoint, "PORTAL_BLOBS_BUCKET": c.blobs.Bucket,
		"PORTAL_BLOBS_ACCESS_KEY": c.blobs.AccessKey, "PORTAL_BLOBS_SECRET_KEY": c.blobs.SecretKey,
	} {
		if val == "" {
			return fmt.Errorf("%s is required once any PORTAL_BLOBS_ variable is set", env)
		}
	}
	store, err := blobs.New(c.blobs)
	if err != nil {
		return fmt.Errorf("PORTAL_BLOBS_ENDPOINT: %w", err)
	}
	c.blobStore = store
	return nil
}
