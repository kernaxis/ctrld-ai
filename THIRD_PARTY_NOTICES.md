# Third-party notices

ctrld-ai is distributed under [Apache-2.0](LICENSE). It uses Go and
third-party modules under their own license terms, including the
[official MCP Go SDK](https://github.com/modelcontextprotocol/go-sdk).
The SDK's license text covers its MIT to Apache-2.0 transition. Upstream
license terms are preserved, not re-licensed by this project.

The exact linked module versions come from the compiled binary's Go build
information, rather than a static list of all modules in `go.mod`.
Each image includes:

- `/usr/share/licenses/ctrld-ai/LICENSE`: ctrld-ai's license.
- `/usr/share/licenses/ctrld-ai/third-party/manifest.txt`: the Go
  toolchain version and linked module versions.
- The original license, copyright and notice files for those components
  in `/usr/share/licenses/ctrld-ai/third-party/`, with paths corresponding
  to their modules.

The build fails if a linked module lacks its root license or the
module source version differs from the binary. The base image retains its
own OS package notices. The SBOM describes image contents but does not
replace these license texts.

For a binary you build and redistribute yourself, run from the source
root with the same Go toolchain:

```sh
make build
sh scripts/collect-licenses.sh ./ctrld-ai ./third-party-licenses
```

Include the project LICENSE and generated directory with that binary.
