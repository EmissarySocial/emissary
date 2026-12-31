/** 
 * This file adds the "accessibility" extension to htmx, which scans 
 * all content for elements that *should* be focusable, then adds 
 * attributes to guarantees that the browser will focus on them and
 * keyboard event handlers that work as an alternative for "clicks"
 */

(function(){

	var api;

	// Elements that a role makes clickable, which the browser does not make focusable or clickable by key
	var ROLES = "a:not([href]),[role=link],[role=button],[role=tab]"

	// Elements that send an htmx request, on a click or on some other trigger
	var REQUESTS = ["get", "post", "put", "patch", "delete"].map(function(method) {
		return "[hx-" + method + "],[data-hx-" + method + "]"
	}).join(",")

	// Elements that the browser already focuses, and clicks on Enter
	var NATIVE = "a[href],button,input,select,textarea,summary"

	/** isClickRequest returns TRUE if a click on this element itself sends its htmx request */
	function isClickRequest(/** @type {Element} */ node) {
		return node.matches(REQUESTS) && api.getTriggerSpecs(node).some(function(spec) {
			return spec.trigger === "click" && spec.from === undefined
		})
	}

	/** isScripted returns TRUE if an element needs this file's help to work from the keyboard */
	function isScripted(/** @type {Element} */ node) {

		if (node.matches(NATIVE)) {
			return false
		}

		if (node.matches(ROLES)) {
			return true
		}

		// RULE: any other role, such as menuitem, belongs to a widget that handles its own keys
		if (node.hasAttribute("role")) {
			return false
		}

		return isClickRequest(node)
	}

	/** onKeydown clicks the focused element on Enter, or on Space unless it is a link */
	function onKeydown(/** @type {KeyboardEvent} */ event) {

		// A widget that handled this key has the last word, and a held key clicks only once
		if (event.defaultPrevented || event.repeat) {
			return
		}

		if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) {
			return
		}

		// RULE: only the focused element is clicked, so typing in a field inside a clickable row does nothing
		var node = event.target

		if (!(node instanceof Element) || !isScripted(node)) {
			return
		}

		var isSpace = (event.key === " ") && !node.matches("a,[role=link]")

		if (event.key !== "Enter" && !isSpace) {
			return
		}

		// Space would otherwise scroll the page
		event.preventDefault()
		node.click()
	}

	document.addEventListener("keydown", onKeydown)

	htmx.defineExtension("a11y", {

		init: function(internalAPI) {
			api = internalAPI
		},

		onEvent: function(/** @type {string} */ name, /** @type {Event} */ event) {

			switch (name) {

				// Guarantee that: 1) interactive elements are focusable,
				// and 2) targeted elements are live regions
				case "htmx:afterProcessNode":

				var element = event.target

				if (event.detail != null) {
					if (event.detail.elt != null) {
						element = event.detail.elt
					}
				}
	
				if (element == null) {
					return
				}
	
				// Make clickable elements focusable, including the root of new content, unless they set a tabindex
				var clickables = Array.from(element.querySelectorAll(ROLES + "," + REQUESTS))

				clickables.push(element)

				clickables.forEach(function(/** @type {HTMLElement} */ node) {
					if (isScripted(node) && !node.hasAttribute("tabindex")) {
						node.tabIndex = 0
					}
				})
	
				// Scan for hx-target attributes and add `aria-live="polite"` to any targeted elements
				element.querySelectorAll("[hx-target],[data-hx-target]").forEach(function(/** @type {HTMLElement} */ node) {
					var target = api.getTarget(node)
					if (target.attributes["aria-live"] == undefined) {
						target.setAttribute("aria-live", "polite")
					}
				})
				break

				// Focus on new content after swapping it in
				case "htmx:afterSwap":
					if (event.target == null)  {
						return
					}

					// event.target.tabIndex = "-1"
					// event.target.focus()
					break;
			}
		}
	})
})();