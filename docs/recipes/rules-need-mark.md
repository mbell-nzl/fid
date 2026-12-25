# The agents' rules can't change without you

The orchestrator lists every merge since FID-b9208d that touches a file on its
list: the files, the lane, your approval or waiver, and who merged it. There must be
at least three.

1. Read the list. Open any merge you don't remember.
2. Check that the policy test on main names every path on the list, and some paths
   that stay Routine or Standard.

Pass if each merge was Assured and you approved it, or you waived it yourself, and
none merged automatically.

```sh
fid epic validation pass FID-8f65bb V1 --actor human:mark --reason "<What you looked at and what you saw>"
```
