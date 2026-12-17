# Commit map

The `linuxptp-daemon` history in this repository was rewritten with
`git filter-repo --path-rename :linuxptp-daemon/`, which places every
historical commit's tree under `linuxptp-daemon/` and changes its hash.
Commit signatures from the standalone repository do not survive the rewrite;
the commits created by the monorepo build are signed by the rewriter.

`<repo>.tsv` is filter-repo's `commit-map`: the first column is the original
SHA in the standalone repository, the second is the SHA in this repository
(an all-zero second column means the commit was dropped).

`<repo>.source` records the source repository, ref, and head commit that was
imported.

To verify provenance of a rewritten commit:

```sh
# In a clone of the standalone repository:
git cat-file -e <original-sha>
git verify-commit <original-sha>
```
