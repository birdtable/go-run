# Task ci-checks's shell, kept out of Taskfile.yml, whose lint refuses it.
set -eo pipefail
for goos in linux darwin windows; do
  (cd tools/gate && GOOS=$goos go vet ./...)
done
