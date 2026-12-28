/**
 * This file lets a modal swap animate as a view transition only when a modal is already open.
 *
 * Every modal response asks htmx for a view transition (HX-Reswap: innerHTML transition:true),
 * so that a modal replacing another resizes smoothly.  The page's own view-transition names
 * are switched off only while a modal is open, so a modal opened over the bare page would
 * lift the page's named elements above the backdrop.  That first open keeps the Modal
 * behavior's own animation instead.  During a swap, the window is drawn by #modal-frame and
 * then by the view-transition group, so that only the contents cross-fade.  See AGENTS.md.
 */

(function() {

	// swapsRunning counts the modal swaps whose view transitions have not finished
	var swapsRunning = 0

	document.addEventListener("htmx:beforeTransition", function(event) {

		var detail = event.detail || {}

		if (!(detail.target instanceof Element) || detail.target.tagName !== "ASIDE") {
			return
		}

		if (document.getElementById("modal") === null) {
			event.preventDefault()
			return
		}

		var modalWindow = document.getElementById("modal-window")

		if (modalWindow !== null) {
			beginSwap(modalWindow)
		}
	})

	// beginSwap strips the window from the modal until htmx's next view transition finishes.
	// The frame stands in for the old window on the frame its snapshot is taken, so nothing blinks.
	function beginSwap(modalWindow) {

		var startViewTransition = document.startViewTransition

		if (typeof startViewTransition !== "function") {
			return
		}

		modalWindow.parentNode.insertBefore(makeFrame(modalWindow), modalWindow)
		swapsRunning++
		document.documentElement.classList.add("modal-swap")

		// Wrap only the next call, which htmx makes as soon as this event returns
		document.startViewTransition = function(update) {

			document.startViewTransition = startViewTransition

			try {
				var transition = startViewTransition.call(document, update)
				transition.finished.then(endSwap, endSwap)
				return transition
			} catch (error) {
				endSwap()
				throw error
			}
		}
	}

	// makeFrame returns an empty window drawn exactly where the modal's window is now
	function makeFrame(modalWindow) {

		var rect = modalWindow.getBoundingClientRect()
		var frame = document.createElement("div")

		frame.id = "modal-frame"
		frame.style.top = rect.top + "px"
		frame.style.left = rect.left + "px"
		frame.style.width = rect.width + "px"
		frame.style.height = rect.height + "px"

		return frame
	}

	// endSwap gives the window back once the last running swap finishes
	function endSwap() {

		swapsRunning--

		if (swapsRunning > 0) {
			return
		}

		swapsRunning = 0
		document.documentElement.classList.remove("modal-swap")

		var frame = document.getElementById("modal-frame")

		if (frame !== null) {
			frame.remove()
		}
	}

})();
