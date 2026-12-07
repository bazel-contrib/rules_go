package sharding_test

import (
	"fmt"
	"log"
	"os"
	"testing"
)

func TestShardStatusFile(t *testing.T) {
	if _, err := os.Stat(os.Getenv("TEST_SHARD_STATUS_FILE")); err != nil {
		log.Fatalf("Expected Go test runner to create TEST_SHARD_STATUS_FILE: %v", err)
	}
}

// Examples are sharded after the tests, so with two shards this example is the
// second entry and must run only in shard 1.
func ExampleShardIndex() {
	fmt.Println(os.Getenv("TEST_SHARD_INDEX"))
	// Output: 1
}
