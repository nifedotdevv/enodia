// Package daemon implements the long-lived Enodia process. It runs the
// watcher engine, keeps the latest coordination state in memory and
// serves it to the CLI (and later hooks and the MCP server) over a Unix
// socket that only the user's account can reach. Requests are answered
// from memory: no git command runs on the request path.
package daemon
