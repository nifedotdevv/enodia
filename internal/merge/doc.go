// Package merge runs background test merges between live agent branches
// using git merge-tree --write-tree, reporting conflicts before either
// branch is merged and without touching any working folder.
package merge
