package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	bolt "github.com/sagernet/bbolt"
)

// Usage recorded with the chain group first turns round once, records
// falling together merged; the marker keeps it from turning back.
func TestMigrateUsageChains(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "usage.db"), 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	put := func(tx *bolt.Tx, chain string, up uint64) {
		record := usageRecord{Time: 60000, Dimensions: map[string]string{"chain": chain, "host": "a"}}
		record.Upload = up
		data, _ := json.Marshal(record)
		if err := tx.Bucket(usageRecordsBucket).Put([]byte(usageRecordKey(record)), data); err != nil {
			t.Fatal(err)
		}
	}
	meta := usageMetadata{}
	err = db.Update(func(tx *bolt.Tx) error {
		_, _ = tx.CreateBucketIfNotExists(usageRecordsBucket)
		_, _ = tx.CreateBucketIfNotExists(usageStateBucket)
		put(tx, "G → C", 1)
		put(tx, "C → G", 2)
		put(tx, "直连", 4)
		if err := migrateUsageChains(tx, &meta); err != nil {
			return err
		}
		return migrateUsageChains(tx, &meta)
	})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]uint64{}
	_ = db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(usageRecordsBucket).ForEach(func(k, v []byte) error {
			var record usageRecord
			_ = json.Unmarshal(v, &record)
			got[record.Dimensions["chain"]] += record.Upload
			if string(k) != usageRecordKey(record) {
				t.Errorf("key %s", k)
			}
			return nil
		})
	})
	if len(got) != 3 || got["G → C"] != 2 || got["C → G"] != 1 || got["直连"] != 4 || meta.ChainOrder != usageChainOrder {
		t.Fatalf("records %v meta %+v", got, meta)
	}
}
