// Package runtime is the hand-written half of the Splicewire API client.
//
// A [Client] holds a base URL, one token or none, and the HTTP client it sends through. A method
// builds a [Request] with one helper call for each argument, sends it with [Client.Do], and reads
// its return value out of the [Response]. Whatever goes wrong is one [*Error], of five kinds.
//
// A test needs no network: a [Recorder] is an HTTP client that keeps each request and answers from
// a list, and [WithHTTPClient] puts it, or any other, in place of the default one.
//
// The package uses the standard library only. Its name is also the name of a standard library
// package, so a file that needs both imports this one under another name.
package runtime
