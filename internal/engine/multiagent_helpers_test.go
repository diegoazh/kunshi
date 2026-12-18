package engine

import "github.com/diegoazh/kunshi/internal/gaexec"

func gaexecOptions(home string) gaexec.Options { return gaexec.Options{Home: home} }
