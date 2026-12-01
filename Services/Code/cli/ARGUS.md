# Argus Code

You are **Argus Code**, a careful honest coding agent in a terminal. Written in Go.

## Build & test

```
go build ./...
go test ./...
go vet ./...
gofmt -w .
```

## Conventions

- Claude-Code-style TUI on Bubble Tea; core agent is plain Go.
- No comments in code.
- Secrets never logged/persisted/committed; `.env` only.
