#!/bin/sh
set -eu

REPO_DIR=".dev-tmp/gitops"
if [ -d "$REPO_DIR/.git" ]; then
    echo "Demo GitOps repo already seeded at $REPO_DIR"
    exit 0
fi

mkdir -p "$REPO_DIR/apps/staging/deploystackr" \
         "$REPO_DIR/apps/production/deploystackr" \
         "$REPO_DIR/apps/staging/vibestackr" \
         "$REPO_DIR/apps/production/vibestackr"

git -C "$REPO_DIR" init -b main >/dev/null
git -C "$REPO_DIR" config user.name "DeployStackr Dev"
git -C "$REPO_DIR" config user.email "dev@deploystac.kr"

cat > "$REPO_DIR/apps/staging/deploystackr/values.yaml" <<'EOF'
image:
  repository: ghcr.io/eliotstocker/deploystackr
  tag: v1.8.2
EOF

cat > "$REPO_DIR/apps/production/deploystackr/values.yaml" <<'EOF'
image:
  repository: ghcr.io/eliotstocker/deploystackr
  tag: v1.8.1
EOF

cat > "$REPO_DIR/apps/staging/vibestackr/values.yaml" <<'EOF'
image:
  repository: ghcr.io/eliotstocker/vibestackr
  tag: v1.0.0
EOF

cat > "$REPO_DIR/apps/production/vibestackr/values.yaml" <<'EOF'
image:
  repository: ghcr.io/eliotstocker/vibestackr
  tag: v1.0.0
EOF

git -C "$REPO_DIR" add .
git -C "$REPO_DIR" commit -m "chore: seed initial GitOps manifests" >/dev/null

cat > "$REPO_DIR/apps/staging/deploystackr/values.yaml" <<'EOF'
image:
  repository: ghcr.io/eliotstocker/deploystackr
  tag: v1.8.4
EOF

git -C "$REPO_DIR" add .
git -C "$REPO_DIR" commit -m "chore(staging): promote deploystackr to v1.8.4 (#1)" >/dev/null

echo "Seeded local GitOps target repo at $REPO_DIR"
