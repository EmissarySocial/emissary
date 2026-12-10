/**
 * This file lets a modal swap animate as a view transition only when a modal is already open.
 *
 * Every modal response asks htmx for a view transition (HX-Reswap: innerHTML transition:true),
 * so that a modal replacing another resizes smoothly.  The page's own view-transition names
 * are switched off only while a modal is open, so a modal opened over the bare page would
 * lift the page's named elements above the backdrop.  That first open keeps the Modal
 * behavior's own animation instead.  See AGENTS.md.
 */

(function() {

	document.addEventListener("htmx:beforeTransition", function(event) {

		var detail = event.detail || {}

		if (!(detail.target instanceof Element) || detail.target.tagName !== "ASIDE") {
			return
		}

		if (document.getElementById("modal") === null) {
			event.preventDefault()
		}
	})

})();
