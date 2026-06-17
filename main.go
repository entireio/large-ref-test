// Command refgen generates many lightweight checkpoint refs in the current
// repository so we can observe how different forges cope with a large number
// of refs.
//
// Each generated ref points at its own single, parent-less commit that holds a
// single file with random content. Refs are laid out as:
//
//	refs/<prefix>/<XY>/<ULID>
//
// where ULID is a freshly generated ULID and XY is its last two characters,
// used as a partition. For example:
//
//	refs/entire/checkpoints/GX/01KVBGX7XF55FX68ZGDRZ9HRGX
package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/object"
)

func main() {
	count := flag.Int("n", 1, "number of checkpoint refs to generate")
	prefix := flag.String("prefix", "refs/entire/checkpoints", "ref namespace prefix")
	repoPath := flag.String("repo", ".", "path to the git repository")
	fileSize := flag.Int("size", 64, "size in bytes of the random file in each commit")
	flag.Parse()

	if *count < 1 {
		log.Fatalf("-n must be >= 1, got %d", *count)
	}

	repo, err := git.PlainOpen(*repoPath)
	if err != nil {
		log.Fatalf("opening repository at %s: %v", *repoPath, err)
	}
	start := time.Now()
	for i := 0; i < *count; i++ {
		id := newULID()
		refName, err := writeCheckpoint(repo, *prefix, id, *fileSize)
		if err != nil {
			log.Fatalf("generating checkpoint %d/%d: %v", i+1, *count, err)
		}
		if *count <= 20 || (i+1)%1000 == 0 || i+1 == *count {
			fmt.Printf("[%d/%d] %s\n", i+1, *count, refName)
		}
	}

	fmt.Printf("done: generated %d refs under %s/ in %s\n", *count, *prefix, time.Since(start).Round(time.Millisecond))
}

// writeCheckpoint creates a blob/tree/commit for a single checkpoint and points
// a new ref at the commit. It returns the full ref name.
func writeCheckpoint(repo *git.Repository, prefix, id string, fileSize int) (plumbing.ReferenceName, error) {
	store := repo.Storer

	// Random file content so blobs differ between checkpoints.
	content := make([]byte, fileSize)
	if _, err := rand.Read(content); err != nil {
		return "", fmt.Errorf("reading random content: %w", err)
	}

	blobHash, err := storeRaw(repo, plumbing.BlobObject, func(o plumbing.EncodedObject) error {
		w, err := o.Writer()
		if err != nil {
			return err
		}
		if _, err := w.Write(content); err != nil {
			return err
		}
		return w.Close()
	})
	if err != nil {
		return "", fmt.Errorf("storing blob: %w", err)
	}

	tree := &object.Tree{
		Entries: []object.TreeEntry{{
			Name: "checkpoint.bin",
			Mode: filemode.Regular,
			Hash: blobHash,
		}},
	}
	treeHash, err := storeRaw(repo, plumbing.TreeObject, tree.Encode)
	if err != nil {
		return "", fmt.Errorf("storing tree: %w", err)
	}

	now := time.Now()
	sig := object.Signature{Name: "refgen", Email: "refgen@entire.io", When: now}
	commit := &object.Commit{
		Author:    sig,
		Committer: sig,
		Message:   fmt.Sprintf("checkpoint %s\n", id),
		TreeHash:  treeHash,
		// No parents: each ref is its own single-commit chain.
	}
	commitHash, err := storeRaw(repo, plumbing.CommitObject, commit.Encode)
	if err != nil {
		return "", fmt.Errorf("storing commit: %w", err)
	}

	partition := id[len(id)-2:]
	refName := plumbing.ReferenceName(fmt.Sprintf("%s/%s/%s", prefix, partition, id))
	ref := plumbing.NewHashReference(refName, commitHash)
	if err := store.SetReference(ref); err != nil {
		return "", fmt.Errorf("setting ref %s: %w", refName, err)
	}
	return refName, nil
}

// storeRaw encodes an object of the given type via encode and stores it,
// returning its hash.
func storeRaw(repo *git.Repository, typ plumbing.ObjectType, encode func(plumbing.EncodedObject) error) (plumbing.Hash, error) {
	obj := repo.Storer.NewEncodedObject()
	obj.SetType(typ)
	if err := encode(obj); err != nil {
		return plumbing.ZeroHash, err
	}
	return repo.Storer.SetEncodedObject(obj)
}

// crockford is the Crockford base32 alphabet used by ULIDs.
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// newULID generates a 26-character ULID: a 48-bit millisecond timestamp
// followed by 80 bits of randomness, encoded in Crockford base32.
func newULID() string {
	var b [16]byte
	ms := uint64(time.Now().UnixMilli())
	b[0] = byte(ms >> 40)
	b[1] = byte(ms >> 32)
	b[2] = byte(ms >> 24)
	b[3] = byte(ms >> 16)
	b[4] = byte(ms >> 8)
	b[5] = byte(ms)
	if _, err := rand.Read(b[6:]); err != nil {
		log.Fatalf("reading ULID randomness: %v", err)
	}
	return encodeULID(b)
}

// encodeULID encodes 16 bytes (128 bits) as 26 Crockford base32 characters.
// The 128 bits are treated as a 130-bit value (2 high zero bits) read 5 bits
// at a time from the most-significant end.
func encodeULID(b [16]byte) string {
	out := make([]byte, 26)
	for k := 0; k < 26; k++ {
		var v int
		for bit := 0; bit < 5; bit++ {
			pos := k*5 + bit // bit position within the 130-bit space
			v <<= 1
			if pos >= 2 { // first 2 positions are the implicit zero padding
				dataBit := pos - 2
				if b[dataBit/8]&(1<<(7-uint(dataBit%8))) != 0 {
					v |= 1
				}
			}
		}
		out[k] = crockford[v]
	}
	return string(out)
}
