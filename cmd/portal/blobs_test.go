package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/IniZio/moor/internal/adapter/blobs"
	"github.com/IniZio/moor/internal/domain"
)

func TestConfigWithNoBlobSettingsHasNoStoreAndStillStarts(t *testing.T) {
	t.Parallel()
	c, err := parseConfig(nil, env(goodEnv()))
	if err != nil {
		t.Fatal(err)
	}
	if c.blobs.Set() {
		t.Errorf("blob settings = %+v, want none", c.blobs)
	}
	if _, ok := c.blobStore.(domain.NoBlobs); !ok {
		t.Fatalf("blob store = %T, want domain.NoBlobs", c.blobStore)
	}
	if _, err := c.blobStore.Head(context.Background(), "k"); !errors.Is(err, domain.ErrNoBlobStore) {
		t.Errorf("head on no store = %v, want ErrNoBlobStore", err)
	}
}

func blobEnv() map[string]string {
	e := goodEnv()
	e["PORTAL_BLOBS_ENDPOINT"] = "http://rustfs:9000"
	e["PORTAL_BLOBS_BUCKET"] = "moor"
	e["PORTAL_BLOBS_REGION"] = "us-east-1"
	e["PORTAL_BLOBS_ACCESS_KEY"] = "ak"
	e["PORTAL_BLOBS_SECRET_KEY"] = "sk"
	e["PORTAL_BLOBS_PREFIX"] = "results"
	return e
}

func TestConfigReadsTheBlobStoreFromTheEnvironment(t *testing.T) {
	t.Parallel()
	c, err := parseConfig(nil, env(blobEnv()))
	if err != nil {
		t.Fatal(err)
	}
	want := blobs.Config{Endpoint: "http://rustfs:9000", Bucket: "moor", Region: "us-east-1", AccessKey: "ak", SecretKey: "sk", Prefix: "results"}
	if c.blobs != want {
		t.Errorf("blob settings = %+v, want %+v", c.blobs, want)
	}
	if _, ok := c.blobStore.(*blobs.Store); !ok {
		t.Errorf("blob store = %T, want *blobs.Store", c.blobStore)
	}
}

func TestConfigRefusesHalfASetOfBlobSettings(t *testing.T) {
	t.Parallel()
	for _, drop := range []string{"ENDPOINT", "BUCKET", "ACCESS_KEY", "SECRET_KEY"} {
		e := blobEnv()
		delete(e, "PORTAL_BLOBS_"+drop)
		_, err := parseConfig(nil, env(e))
		if err == nil || !strings.Contains(err.Error(), "PORTAL_BLOBS_") {
			t.Errorf("without %s: %v, want an error naming the PORTAL_BLOBS_ variables", drop, err)
		}
	}
	e := blobEnv()
	e["PORTAL_BLOBS_SECRET_KEY"] = ""
	if _, err := parseConfig(nil, env(e)); err == nil || strings.Contains(err.Error(), "sk") {
		t.Errorf("without the secret key: %v", err)
	}
}
