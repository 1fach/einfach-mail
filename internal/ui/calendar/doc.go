// Package calendar is the Calendar feature pane: a week that starts on the region's first weekday, shown as
// a time grid or an agenda, a mini month to pick weeks, and the guarded event
// composer that creates, edits, deletes and recovers events through
// [appcalendar.CalendarWorkflow].
//
// [View] structurally satisfies the workspace FeaturePane contract without
// importing the workspace package. All View state is owned by the UI thread;
// workflow calls run on goroutines that publish their results back through
// PostUI and are cancelled by Close.
package calendar
