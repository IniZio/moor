package shadowforge

// BasesFetched is how many old files sh fetched for pushes outside receive-pack's quarantine.
func BasesFetched(sh *Shadow) int64 { return sh.basesFetched.Load() }
