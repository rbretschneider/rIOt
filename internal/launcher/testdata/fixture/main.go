// Command fixture is the tiny program the launcher tests build to get genuine
// executables with an embedded version. It is never run.
package main

var version = "dev"

func main() { println(version) }
