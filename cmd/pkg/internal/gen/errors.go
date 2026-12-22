package main

import "errors"

// errNoPin is a tool a scaffold pins that mise.toml doesn't.
var errNoPin = errors.New("no pin in " + miseFile)
