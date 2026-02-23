# Contributing to goPostgrily

Thank you for considering contributing to goPostgrily!

## Development Guidelines

### Running Tests

```bash
go test ./...
```

Or use the Makefile:

```bash
make test
```

### Code Style

- Run `go fmt ./...` before committing
- Run `go vet ./...` to check for common issues
- No panics in library code — return errors instead

### Dependencies

Do not add new runtime dependencies without prior discussion in an issue.

### Pull Requests

1. Fork the repository
2. Create a feature branch
3. Make your changes
4. Ensure all tests pass
5. Submit a pull request

## Questions?

Open an issue for any questions or concerns.
