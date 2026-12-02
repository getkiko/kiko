package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	bolt "github.com/sagernet/bbolt"
)

// Usage recorded with the chain group first turns round once, a batch at
// a time, records falling together merged, the open connections'
// checkpoints too; the marker keeps it from turning back.
func TestMigrateUsageChains(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "usage.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	put := func(tx *bolt.Tx, at int64, chain string, up uint64) {
		record := usageRecord{Time: at, Dimensions: map[string]string{"chain": chain, "host": "a"}}
		record.Upload = up
		data, _ := json.Marshal(record)
		if err := tx.Bucket(usageRecordsBucket).Put([]byte(usageRecordKey(record)), data); err != nil {
			t.Fatal(err)
		}
	}
	const records = usageChainBatch + 10
	err = db.Update(func(tx *bolt.Tx) error {
		_, _ = tx.CreateBucketIfNotExists(usageRecordsBucket)
		_, _ = tx.CreateBucketIfNotExists(usageStateBucket)
		for i := range records {
			put(tx, int64(i)*60000, "G → C", 1)
		}
		put(tx, 0, "C → G", 2)
		put(tx, 0, "直连", 4)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	meta := usageMetadata{}
	checkpoints := map[string]usageCheckpoint{"c1": {Dimensions: map[string]string{"chain": "G → C"}}, "c2": {}}
	if err := migrateUsageChains(db, &meta, checkpoints); err != nil {
		t.Fatal(err)
	}
	if err := migrateUsageChains(db, &meta, checkpoints); err != nil {
		t.Fatal(err)
	}
	got := map[string]uint64{}
	count := 0
	_ = db.View(func(tx *bolt.Tx) error {
		if tx.Bucket(usageChainBucket) != nil {
			t.Error("moved bucket left")
		}
		return tx.Bucket(usageRecordsBucket).ForEach(func(k, v []byte) error {
			var record usageRecord
			_ = json.Unmarshal(v, &record)
			got[record.Dimensions["chain"]] += record.Upload
			count++
			if string(k) != usageRecordKey(record) {
				t.Errorf("key %s", k)
			}
			return nil
		})
	})
	// Minute 0's "G → C" and "C → G" turn into each other's.
	if count != records+2 || got["C → G"] != records || got["G → C"] != 2 || got["直连"] != 4 ||
		meta.ChainOrder != usageChainOrder || meta.ChainMoving || meta.ChainCursor != "" || checkpoints["c1"].Dimensions["chain"] != "C → G" {
		t.Fatalf("records %d %v meta %+v", count, got, meta)
	}
}
