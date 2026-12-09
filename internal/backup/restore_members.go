package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/mbell-nzl/fid/internal/export"
)

// verifyFolderMembers checks the uncompressed Git blobs against the export
// manifest before constructing an archive. Import subsequently validates the
// complete manifest and journal semantics. Duplicate declarations are refused
// before reading any member contents. Git object IDs pin both reads to the
// fetched commit, so recompression cannot change the verified contents.
func verifyFolderMembers(repository clone, commit, id string) error {
	var payload bytes.Buffer
	if _, err := folderBlob(repository, commit, id+"/manifest.json", &payload); err != nil {
		return err
	}
	if checks := export.ManifestVersionChecks(payload.Bytes()); len(checks) != 0 {
		return damaged(id, checks...)
	}
	var manifest struct {
		Entries []struct {
			Path      string `json:"path"`
			Digest    string `json:"digest"`
			SizeBytes int64  `json:"size_bytes"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(payload.Bytes(), &manifest); err != nil {
		return damaged(id, folderCheck(CheckManifestInvalid, "%s/manifest.json is not a manifest: %v", id, err))
	}
	declared := make(map[string]bool, len(manifest.Entries))
	for _, entry := range manifest.Entries {
		if declared[entry.Path] {
			return damaged(id, folderCheck("duplicate-entry", "%s/%s is declared more than once by manifest.json", id, entry.Path))
		}
		declared[entry.Path] = true
	}
	members, err := listFolderMembers(repository, commit, id, export.ArchiveResourceLimits())
	if err != nil {
		return err
	}
	available := make(map[string]folderMember, len(members))
	for _, member := range members {
		available[member.name] = member
	}
	for _, entry := range manifest.Entries {
		member, found := available[entry.Path]
		if !found {
			return damaged(id, folderCheck("entry-missing", "%s/%s is missing", id, entry.Path))
		}
		if member.size != entry.SizeBytes {
			return damaged(id, folderCheck("size-mismatch", "%s/%s has size %d, but manifest.json records %d", id, entry.Path, member.size, entry.SizeBytes))
		}
		hash := sha256.New()
		if err := repository.stream(hash, "cat-file", "blob", member.oid); err != nil {
			return failure(KindInternal, err, "read %s/%s from the backup repository", id, entry.Path)
		}
		if digest := "sha256:" + hex.EncodeToString(hash.Sum(nil)); digest != entry.Digest {
			return damaged(id, folderCheck(CheckMemberDigest, "%s/%s has digest %s, but manifest.json records %q", id, entry.Path, digest, entry.Digest))
		}
	}
	for _, member := range members {
		if member.name != "manifest.json" && !declared[member.name] {
			return damaged(id, folderCheck("entry-extra", "%s/%s is not declared by manifest.json", id, member.name))
		}
	}
	return nil
}
