package ascache

// CacheMode names how a single Load uses the cache.  Set it with WithCacheMode.
type CacheMode string

// isKnown returns TRUE if the mode is one of the CacheMode constants.
func (mode CacheMode) isKnown() bool {

	switch mode {
	case CacheModeReadWrite, CacheModeReadOnly, CacheModeWriteOnly, CacheModeCacheOnly:
		return true
	}

	return false
}
