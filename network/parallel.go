package network

import "sync"

// CatalogConcurrency is how many catalog lookups (plugin versions, artifact fetches) one list or plan runs at the
// same time. Lookups of different plugins are independent; running them one after another made the plugin
// updates list and the auto-update plan take one catalog round trip per plugin.
var CatalogConcurrency = 8

// forEachParallel calls fn(i) for i in [0, n) with at most limit calls running at once and returns when all are
// done. fn writes its result to its own slot, so callers keep the order of their input.
func forEachParallel(n, limit int, fn func(i int)) {
	if n == 0 {
		return
	}
	if limit < 1 {
		limit = 1
	}
	if limit > n {
		limit = n
	}
	if limit == 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < limit; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				fn(i)
			}
		}()
	}
	for i := 0; i < n; i++ {
		next <- i
	}
	close(next)
	wg.Wait()
}
