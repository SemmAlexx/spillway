# Dependency and redistribution review

Versions are pinned in go.mod/go.sum, the npm lock and the hashed optional Python provider lock. DEPENDENCY_INVENTORY.json records installed package versions; THIRD_PARTY_NOTICES.txt preserves upstream runtime license texts. The browser production bundle carries React, React DOM, Scheduler and Phosphor notices. Original application code and synthetic inputs are MIT.

Go modules are used through their upstream MIT/BSD/Apache-style terms as recorded in the notices; go-sqlite3 is MIT and SQLite is public domain. Optional Python inference uses MLX/MLX-LM and the pinned public Qwen checkpoint under their own terms. The model card declares Apache-2.0. Model weights, Python environments, Go module cache, toolchains, Collector binaries and node_modules are excluded from source/releases.

The official Collector 0.167.0 was installed separately for native verification. The source package includes only its original configuration and a verification manifest, not the binary. Static walkthrough archives include bundled browser code plus the upstream notice texts and original MIT license. They exclude the Go/Python backend and the private SQLite workspace.

License inventory is a reproducible evidence record of this release's installed packages, not a legal opinion or a promise about future versions. Run scripts/dependency_inventory.py after changing the dependency graph and review new licenses before publication.
