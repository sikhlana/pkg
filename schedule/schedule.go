// Package schedule runs a service's periodic jobs on cron schedules, once per tick across all of its replicas. Jobs
// are fixed in code ([ProvideJob], [NewJob]) or listed as keyed entries by a [Source] the app implements, such as
// per-tenant jobs kept in a database. Each tick is claimed on lock under a name for that tick, in the job's timezone,
// and a tick whose job is still running is skipped unless the job allows overlapping runs. [Module] provides the
// [Scheduler]; only a command that lists [ProvideRunner] runs it.
package schedule
