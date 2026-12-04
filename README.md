# syntax

Symbol extraction with tree-sitter grammars compiled to WebAssembly and run in
wazero, shared by scoutbin tools. No cgo.

- `engine` parses files with the embedded grammars and exposes the node list of a syntax tree
- `lang` lists the built-in languages and detects the language of a file
- `symbols` is the data model of the symbols a file defines
- `shape` fingerprints the structure of code

The grammar build is reproducible: see `scripts/grammars`. Third-party notices
are in `NOTICE`.

## Stability

Pre-1.0, with no compatibility promise. Consumers pin an exact commit.
