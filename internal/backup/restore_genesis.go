package backup

import (
	"archive/zip"
	"bufio"
	"crypto/sha256"
	"fmt"
)

// archiveGenesisHash reads the first Event before installation. Import checks
// its canonical encoding before publishing the ledger, so hashing this line
// gives the same genesis hash as journal.HashEvent without a post-import read.
func archiveGenesisHash(path, id string) (string, error) {
	archive, err := zip.OpenReader(path)
	if err != nil {
		return "", failure(KindInternal, err, "open the restore's archive for its genesis Event")
	}
	defer func() { _ = archive.Close() }()
	const member = "journal/00000001.jsonl"
	input, err := archive.Open(member)
	if err != nil {
		return "", damaged(id, folderCheck("journal-invalid", "read %s for the genesis Event: %v", member, err))
	}
	defer func() { _ = input.Close() }()
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	if !scanner.Scan() {
		return "", damaged(id, folderCheck("journal-invalid", "%s has no readable genesis Event (read error: %v)", member, scanner.Err()))
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(scanner.Bytes())), nil
}
