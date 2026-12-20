# Local Go module cache

Use .tmp/build-cache/ for the optional Go file proxy. Docker falls back to proxy.golang.org.
For restricted builds, copy the public module .info, .mod and .zip files listed in
go.mod from the host Go module cache (cache/download), preserving their relative
paths. Go checks the modules against go.sum. Do not put credentials here.
