#!/bin/sh
# After every merge into main: build mail-tools, put the exe into the program folder. The running program notices the new file and
# restarts itself; the rules there stay as they are. Runs in the background so the merge does not wait; output in dist/install.log.
# A failure opens a message window, because nobody reads the log of a merge that looked fine.
#
# Called by .git/hooks/post-merge in the main checkout (not in Git, `docs/program.md` "Startbare Datei"):
#   #!/bin/sh
#   [ ! -f cmd/build/post-merge.sh ] || exec sh cmd/build/post-merge.sh
# The program folder is named once: git config mailtools.install <folder>. Without it nothing is installed.
# Git's own hook argument (squash or not) is not passed on: the only argument here is another program folder, for tests.
dir=${1:-$(git config --type=path --get mailtools.install)}
[ -n "$dir" ] || exit 0
[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || exit 0
mkdir -p dist

failed() {
	sh cmd/build/window.sh "Mail-Tools: Installation fehlgeschlagen" <<-END
		Die neue Fassung von Mail-Tools ist nicht in $dir installiert. Dort läuft weiter die bisherige.

		$(tail -n 8 dist/install.log)

		Protokoll: $(pwd -W 2>/dev/null || pwd)/dist/install.log
		Nach dem Beheben im Repository-Ordner ausführen: go run ./cmd/build -install "$dir"
	END
}

(
	trap '' HUP
	go run ./cmd/build -install "$dir" || failed
) > dist/install.log 2>&1 < /dev/null &
exit 0
