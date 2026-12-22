package main

import "errors"

// errReadmeProblems is readme lint finding at least one README departing from its outline.
var errReadmeProblems = errors.New("README problems")
