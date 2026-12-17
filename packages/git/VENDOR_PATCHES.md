# Vendored patches

- `go-billy/v5/osfs/os_wasip2.go`: copy of `os_wasip1.go` retagged
  `wasip2` (Lock/Unlock no-ops, rename via os.Rename). Upstream
  billy has no wasip2 file, so osfs does not compile for
  GOOS=wasip2 without it.
- `go-git/v5/worktree_wasip2.go`: wasip2 `fillSystemInfo` based on
  the js variant, adapted to wasip2 `syscall.Stat_t` (nanosecond
  Ctime, uint64 Dev/Ino).

Re-run `go mod vendor` and re-apply when bumping go-git/go-billy.
