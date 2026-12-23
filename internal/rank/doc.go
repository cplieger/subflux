// Package rank answers how well a subtitle's release fits the video's, as
// tri-state facts and a Fit grade, never a numeric score. It reads release
// names with arrapi's releasename/upstream; the source families are rank's
// own mapping of those facts, and a season pack is epmarker's reading of
// the bounded episode name. Ordering and picking live in search.
package rank
