// Package stitch implements sliding-window rolling screenshot stitching using
// row/block hashing and SAD alignment while rejecting sticky headers/sidebars and
// bounding peak memory to the active comparison window plus confirmed strips.
//
// Ownership: Agent B (capture-stitch) ONLY.
package stitch
