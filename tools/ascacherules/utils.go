package ascacherules

import "cmp"

// clamp returns "mid", bounded to the range between "lowest" and "highest"
func clamp[T cmp.Ordered](lowest T, mid T, highest T) T {

	if lowest > highest {
		return highest
	}

	if lowest > mid {
		return lowest
	}

	if mid > highest {
		return highest
	}

	return mid
}
