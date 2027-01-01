#!/bin/bash
set -eo pipefail
test -d .git
git sparse-checkout disable
for file in .git/config .git/config.worktree; do
  test -f "$file" || continue
  for key in core.sparseCheckout core.sparseCheckoutCone index.sparse; do
    git config --file "$file" --unset-all "$key" || test "$?" = 5
  done
done
rm -f .git/info/sparse-checkout
git ls-files -t | awk '$1 == "S" { exit 1 }'
