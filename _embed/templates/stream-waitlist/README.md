# Waitlist

A page that collects names and email addresses from people who want in before you are ready for them. Visitors fill in their name, email address, and an optional Fediverse handle, and each signup is saved as a [waitlist entry](../stream-waitlist-entry/README.md) beneath the page. The page's owner works through the list from the **Entries** tab.

This template began as the launch waitlist on Bandwagon.fm, generalized so that any Emissary site can run one.

## What the page author configures

The page title, address, and icon; the prompt shown above the form (Markdown); the words on the signup button; and the confirmation that replaces the form once a visitor joins (Markdown). Widgets and page width work as they do on the contact form, through `base-widget-editor`.

Saving the settings publishes the page, and a published waitlist accepts signups. An unpublished one accepts signups only from its author and domain owners, for testing.

## Who sees the entries

Only domain owners. Each entry holds a visitor's email address, so the **Entries** tab, the list behind it, and every entry are closed to everyone else, including the page's own author and editors. A page author who is not a domain owner can edit the page but cannot see who joined. [AGENTS.md](AGENTS.md) explains the rules that keep it that way.

The list is oldest first, numbered in the order people joined, and loads 30 rows at a time as you scroll. Selecting a row opens that entry, where an owner can set its status (Waiting, Invited, Joined, or Declined), keep private notes, or remove it. Deleting the waitlist page deletes every entry with it.

## No spam protection yet

Like the contact form, this page ships with no bot defense: no honeypot, no rate limit, no timing check. A bot that finds the form can fill the list with junk entries, which are stored, unlike a junk contact-form message. That work is tracked in `emissary-specs/projects/FORM-SPAM-PREVENTION.md`.
