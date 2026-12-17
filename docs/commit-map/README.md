# Commit provenance

The `linuxptp-daemon` history was imported with
`git subtree add --prefix=linuxptp-daemon`. Subtree copies the original
commits into this repository unchanged, so their SHAs and signatures match the
standalone repository. Every imported commit is verifiable in place:

```sh
git verify-commit <sha>
```

`<repo>.source` records the source repository, ref, and head commit that was
imported. The import merge's second parent is that head, so the topology ties
the imported history back to the standalone repository without a SHA map.

Path-scoped history across the import needs the standalone repository or
`git subtree split -P linuxptp-daemon`; `git blame` follows the imported
commits directly.
