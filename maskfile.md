# WOL Server Task Runner
# Run with: mask <task>

## verify
> Build, lint, and test the entire project
```bash
set -e
echo "=== tidy ==="
go mod tidy
echo "=== vet ==="
go vet ./...
echo "=== build ==="
go build ./...
echo "=== test ==="
go test ./... -count=1
echo "=== ALL CLEAN ==="
```

## fmt
> Format all Go source files
```bash
go fmt ./...
```

## templ
> Regenerate templ Go code from .templ source files
```bash
go run github.com/a-h/templ/cmd/templ@latest generate
```

## dev
> Full development cycle: templ → build → test
```bash
set -e
mask templ
mask verify
```

## clean
> Remove generated files
```bash
rm -f views/*_templ.go
rm -f wol-server wol-migrate
rm -f wol.db wol.db-wal wol.db-shm
```
