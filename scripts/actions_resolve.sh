#!/bin/sh
# Every `uses: owner/repo@ref` in .github/workflows must name a tag or a branch that exists.
# GitHub resolves actions only when a workflow runs, so a wrong ref in release.yml stays hidden
# until a tag, and then the release fails before publishing anything: v0.1.0's first run died
# on sigstore/cosign-installer@v4, which has no v4 tag. This finds it on every push instead.
set -eu
fail=0
for ref in $(grep -hoE 'uses:[[:space:]]*[A-Za-z0-9_.-]+/[A-Za-z0-9_./-]+@[A-Za-z0-9_.-]+' .github/workflows/*.yml \
	| sed 's/uses:[[:space:]]*//' | sort -u); do
	repo=$(echo "${ref%@*}" | cut -d/ -f1-2)
	version=${ref#*@}
	case "$version" in
	[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]*) continue ;; # a commit SHA
	esac
	if git ls-remote --exit-code "https://github.com/$repo" "refs/tags/$version" "refs/heads/$version" >/dev/null 2>&1; then
		echo "ok   $ref"
	else
		echo "FAIL $ref: no tag or branch $version in $repo"
		fail=1
	fi
done
exit $fail
