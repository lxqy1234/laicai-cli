//go:build laicai_dev

package desktop

// Separate binary and keychain namespace for the local Miaoda Vite entry point.
// A development build cannot be redirected at the public application.
const baseURL = "http://127.0.0.1:18087"
const service = "laicai.cli.v2.dev"
const environment = "dev"
