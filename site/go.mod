// motel's website: one binary that serves the homepage, run as an
// ordinary motel app. Standard library only.
module github.com/smallhoursorg/motel/site

// The Go toolchain is pinned by the golang image in docker-compose.yml —
// no toolchain directive needed here.
go 1.27.1
