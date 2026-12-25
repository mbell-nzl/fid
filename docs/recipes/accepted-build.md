# Only the installed fid can touch a real ledger

The orchestrator puts a full copy of fid's ledger and a separate backup folder on
the protected list. It runs a read, a write, a rebuild, a restore into an empty
folder and a backup, first with a build from an unmerged branch, then with `go run`.
From a second copy that isn't on the list, and has one extra record, it tries a
backup to the same backup folder. The empty restore folder is on the list too. Then
it uses the accepted build, the one accepted before it, and the accepted build in
kauri.

1. Read each refusal. It should name both builds and say what to do.
2. Compare the file digests and the backup's last commit from before and after each
   refusal.

Pass if every unaccepted try was refused and changed nothing, and the accepted
builds worked everywhere.

```sh
fid epic validation pass FID-8f65bb V5 --actor human:mark --reason "<What you looked at and what you saw>"
```
