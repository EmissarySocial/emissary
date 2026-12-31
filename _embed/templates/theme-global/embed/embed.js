(function() {

	"use strict";

	// RULE: an iframe resizes only itself, so its window must be the sender. A sandboxed iframe has no usable origin.
	var findIframe = function(sender, src) {

		var iframes = document.querySelectorAll("iframe");

		for (var i = 0; i < iframes.length; i++) {
			if (iframes[i].contentWindow === sender && iframes[i].getAttribute("src") === src) {
				return iframes[i];
			}
		}

		return null;
	}

	var receiveMessage = function(event) {

		var message = event.data

		if (message == null) {
			return;
		}

		if (typeof message !== "object") {
			return;
		}

		if (Array.isArray(message)) {
			return;
		}

		if (message.action !== "resize") {
			return;
		}

		if (typeof message.height !== "number") {
			return;
		}

		var target = findIframe(event.source, message.src);

		if (target === null) {
			return;
		}

		target.hidden = false;
		target.scrolling = "no";
		target.style.border = "none";
		target.style.width = "100%";
		target.style.height = message.height + "px";
		target.style.overflow = "hidden";
	}

	window.addEventListener("message", receiveMessage)

})();