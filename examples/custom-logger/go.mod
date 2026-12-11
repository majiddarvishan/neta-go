module github.com/majiddarvishan/neta-go/examples/custom-logger

go 1.23

require (
	github.com/majiddarvishan/fluxlog v0.3.2
	github.com/majiddarvishan/neta-go/v2 v2.0.0
	github.com/rs/zerolog v1.35.1
)

require (
	github.com/mattn/go-colorable v0.1.14 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	golang.org/x/sys v0.29.0 // indirect
	gopkg.in/natefinch/lumberjack.v2 v2.2.1 // indirect
)

replace github.com/majiddarvishan/neta-go/v2 => ../..
