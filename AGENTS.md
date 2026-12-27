# Project Instructions

## Spelling Convention

**Use British English spelling exclusively** in all documentation and code.

### Common Examples

- Use "organise" not "organize"
- Use "colour" not "color"
- Use "initialise" not "initialize"
- Use "analyse" not "analyze"
- Use "centre" not "center"
- Use "licence" (noun) / "license" (verb)
- Use "behaviour" not "behavior"
- Use "optimise" not "optimize"

### Application

This applies to:
- All code comments and documentation
- Variable names, function names, and identifiers
- README files and markdown documentation
- Log messages and user-facing strings
- Error messages
- Test descriptions

### Examples in Code

```go
// Good
func OptimiseImages() error
func AnalyseMetadata() error
var colourProfile string

// Bad
func OptimizeImages() error
func AnalyzeMetadata() error
var colorProfile string
```

**Note**: Existing code may use American spelling. When refactoring or adding new features, convert to British spelling where appropriate.

## Commit Message Format

Follow [Linus Torvalds's commit message guidelines](https://github.com/torvalds/subsurface-for-dirk/blob/master/CONTRIBUTING.md#commit-messages):

- Imperative subject line of at most **50 characters**, with **no trailing full stop** (e.g. `Check Glacier archive status before restoring`).
- One blank line after the subject.
- Body written as **prose paragraphs** (no bullet lists) wrapped at **72 characters**, explaining *why* the change was made rather than restating the diff.

## Pull Requests

- Keep pull requests **small, focused, and atomic** so each can be reviewed independently.
- Split multi-part work into ordered dependent layers using `gh stack` when changes build on one another.
- Ensure `make test`, `go vet ./...`, and `-race` tests pass with high patch coverage before opening or updating a PR.

## Licence

This project is licensed under the **GNU General Public License v3.0 (GPL-3.0)** (see [LICENSE](LICENSE)). All contributions must be compatible with GPL-3.0.
