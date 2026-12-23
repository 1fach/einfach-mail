// Package calendar is the Calendar feature pane. [View] satisfies the workspace
// FeaturePane contract without importing the workspace package. The UI thread
// owns all View state. Workflow calls run on goroutines that post their results
// back through PostUI and are cancelled by Close.
package calendar
