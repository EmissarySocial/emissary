package mastodon

import (
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EmissarySocial/emissary/model"
	"github.com/benpate/derp"
	"github.com/benpate/toot"
	"github.com/benpate/toot/object"
	"github.com/benpate/toot/txn"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// TestMapDocumentToTags confirms only usable hashtags are kept, without their leading "#"
func TestMapDocumentToTags(t *testing.T) {

	// tagsOf returns the tags of a Note with this "tag" property
	tagsOf := func(tags any) []object.StatusTag {
		return mapDocumentToTags(m0Document(map[string]any{"type": "Note", "tag": tags}))
	}

	t.Run("a document with no tags yields an empty list, never nil", func(t *testing.T) {
		tags := mapDocumentToTags(m0Document(map[string]any{"type": "Note"}))
		require.NotNil(t, tags)
		require.Empty(t, tags)
		require.Empty(t, mapDocumentToTags(m0Document(nil)))
	})

	t.Run("hashtags among other tags, in order", func(t *testing.T) {
		require.Equal(t,
			[]object.StatusTag{
				{Name: "golang", URL: "https://other.test/tags/golang"},
				{Name: "NoHash", URL: "https://other.test/tags/nohash"},
				{Name: "#double", URL: "https://other.test/tags/double"},
				{Name: "byid", URL: "https://other.test/tags/byid"},
			},
			tagsOf([]any{
				map[string]any{"type": "Hashtag", "name": "#golang", "href": "https://other.test/tags/golang"},
				map[string]any{"type": "Mention", "name": "@ada", "href": "https://other.test/users/ada"},
				map[string]any{"type": "Hashtag", "name": "NoHash", "href": "https://other.test/tags/nohash"},
				map[string]any{"type": "Emoji", "name": ":wave:", "icon": map[string]any{"url": "https://other.test/wave.png"}},
				map[string]any{"type": "Hashtag", "name": "##double", "href": "https://other.test/tags/double"},
				map[string]any{"type": "Hashtag", "name": "#byid", "id": "https://other.test/tags/byid"},
			}))
	})

	t.Run("hashtags with no name or no address are left out", func(t *testing.T) {
		require.Empty(t, tagsOf([]any{
			map[string]any{"type": "Hashtag", "name": "#", "href": "https://other.test/tags/empty"},
			map[string]any{"type": "Hashtag", "href": "https://other.test/tags/noname"},
			map[string]any{"type": "Hashtag", "name": "#noaddress"},
			map[string]any{"type": "hashtag", "name": "#lowercase", "href": "https://other.test/tags/lowercase"},
			map[string]any{"name": "#notype", "href": "https://other.test/tags/notype"},
		}))
	})

	t.Run("a carriage return is dropped as a value is read, and every other space is kept", func(t *testing.T) {
		require.Equal(t,
			[]object.StatusTag{{Name: "spaced\n", URL: " https://other.test/tags/spaced\t"}},
			tagsOf([]any{map[string]any{"type": "Hashtag", "name": "#spaced\r\n", "href": " https://other.test/tags/spaced\t"}}))
	})

	t.Run("a single tag that is not in a list", func(t *testing.T) {
		require.Equal(t,
			[]object.StatusTag{{Name: "solo", URL: "https://other.test/tags/solo"}},
			tagsOf(map[string]any{"type": "Hashtag", "name": "#solo", "href": "https://other.test/tags/solo"}))
	})

	t.Run("tags of the wrong shape", func(t *testing.T) {
		require.Empty(t, tagsOf([]any{nil, 7, true, []any{}, map[string]any{}}))
		require.Empty(t, tagsOf("just text"))
		require.Empty(t, tagsOf(42))
	})
}

// TestMapDocumentToMediaAttachments confirms which attachments are media, and what each one reports
func TestMapDocumentToMediaAttachments(t *testing.T) {

	// mediaOf returns the media of a Note with this "attachment" property
	mediaOf := func(attachments any) []object.MediaAttachment {
		return mapDocumentToMediaAttachments(m0Document(map[string]any{"type": "Note", "attachment": attachments}))
	}

	t.Run("a document with no attachments yields an empty list, never nil", func(t *testing.T) {
		media := mapDocumentToMediaAttachments(m0Document(map[string]any{"type": "Note"}))
		require.NotNil(t, media)
		require.Empty(t, media)
		require.Empty(t, mapDocumentToMediaAttachments(m0Document(nil)))
	})

	t.Run("an image with every property", func(t *testing.T) {
		require.Equal(t,
			[]object.MediaAttachment{{
				ID:          "https://other.test/media/1",
				Type:        "image",
				URL:         "https://other.test/files/1.png",
				PreviewURL:  "https://other.test/files/1.png",
				Description: "A described picture",
				Meta:        map[string]any{"original": map[string]any{"width": 640, "height": 480}},
			}},
			mediaOf([]any{map[string]any{
				"id":        "https://other.test/media/1",
				"type":      "Image",
				"mediaType": "image/png",
				"url":       "https://other.test/files/1.png",
				"name":      "A described picture",
				"width":     640,
				"height":    480,
			}}))
	})

	t.Run("a single attachment that is not in a list, named by its address when it has no ID", func(t *testing.T) {
		media := mediaOf(map[string]any{"type": "Document", "mediaType": "image/jpeg", "url": "https://other.test/a.jpg"})
		require.Len(t, media, 1)
		require.Equal(t, "https://other.test/a.jpg", media[0].ID)
		require.Equal(t, "image", media[0].Type)
		require.Equal(t, map[string]any{}, media[0].Meta, "no size is an empty object, never null")
	})

	t.Run("video and audio have no preview", func(t *testing.T) {
		media := mediaOf([]any{
			map[string]any{"type": "Document", "mediaType": "video/mp4", "url": "https://other.test/v.mp4"},
			map[string]any{"type": "Audio", "url": "https://other.test/a.ogg"},
		})
		require.Len(t, media, 2)
		require.Equal(t, "video", media[0].Type)
		require.Equal(t, "", media[0].PreviewURL)
		require.Equal(t, "audio", media[1].Type)
		require.Equal(t, "", media[1].PreviewURL)
	})

	t.Run("attachments that are not files, or have no address, are left out", func(t *testing.T) {
		require.Empty(t, mediaOf([]any{
			map[string]any{"type": "Link", "href": "https://other.test/page"},
			map[string]any{"type": "PropertyValue", "name": "Pronouns", "value": "they/them"},
			map[string]any{"type": "Image"},
			map[string]any{"type": "Image", "url": ""},
			map[string]any{"url": "https://other.test/untyped.png"},
			map[string]any{"type": "image", "url": "https://other.test/lowercase.png"},
			map[string]any{},
			nil,
			7,
		}))
	})

	t.Run("sizes in every number type, and sizes that cannot be used", func(t *testing.T) {

		// metaOf returns the meta of one image with these dimensions
		metaOf := func(width any, height any) map[string]any {
			media := mediaOf([]any{map[string]any{"type": "Image", "url": "https://other.test/x.png", "width": width, "height": height}})
			require.Len(t, media, 1)
			return media[0].Meta
		}

		sized := map[string]any{"original": map[string]any{"width": 4, "height": 3}}

		require.Equal(t, sized, metaOf(4, 3))
		require.Equal(t, sized, metaOf(int32(4), int32(3)), "a size read back from the database")
		require.Equal(t, sized, metaOf(int64(4), int64(3)))
		require.Equal(t, sized, metaOf(4.0, 3.0), "a size decoded from JSON")
		require.Equal(t, sized, metaOf("4", "3"), "a size sent as text")

		require.Equal(t, map[string]any{}, metaOf(4, nil))
		require.Equal(t, map[string]any{}, metaOf(nil, 3))
		require.Equal(t, map[string]any{}, metaOf(0, 0))
		require.Equal(t, map[string]any{}, metaOf(-4, 3))
		require.Equal(t, map[string]any{}, metaOf("wide", "tall"))
		require.Equal(t, map[string]any{}, metaOf([]any{4}, map[string]any{"height": 3}))
	})
}

// TestMapAttachmentType confirms the MIME type decides first, and the object type only when it cannot
func TestMapAttachmentType(t *testing.T) {

	check := func(name string, objectType string, mediaType string, want string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			require.Equal(t, want, mapAttachmentType(m0Document(map[string]any{"type": objectType, "mediaType": mediaType})))
		})
	}

	check("an image by MIME type", "Document", "image/webp", "image")
	check("a video by MIME type", "Document", "video/webm", "video")
	check("audio by MIME type", "Document", "audio/mpeg", "audio")
	check("the MIME type wins over the object type", "Video", "image/gif", "image")
	check("a video by object type", "Video", "", "video")
	check("audio by object type", "Audio", "", "audio")
	check("an image by object type", "Image", "", "image")
	check("a document with no MIME type is an image", "Document", "", "image")
	check("an unknown MIME type falls back to the object type", "Audio", "application/octet-stream", "audio")
	check("a MIME type in capitals is not recognized", "Document", "VIDEO/MP4", "image")
	check("a MIME type with no slash is not recognized", "Document", "video", "image")
	check("nothing at all is an image", "", "", "image")
}

// TestAccountMemo confirms each address is loaded once, whatever the answer and however many ask
func TestAccountMemo(t *testing.T) {

	t.Run("a found account is loaded once", func(t *testing.T) {
		memo := newAccountMemo()
		loads := 0
		load := func() (object.Account, bool) {
			loads++
			return object.Account{ID: "one"}, true
		}

		for range 3 {
			account, found := memo.get("https://other.test/users/one", load)
			require.True(t, found)
			require.Equal(t, "one", account.ID)
		}

		require.Equal(t, 1, loads)
	})

	t.Run("a missing account is remembered as missing", func(t *testing.T) {
		memo := newAccountMemo()
		loads := 0
		load := func() (object.Account, bool) {
			loads++
			return object.Account{}, false
		}

		_, found := memo.get("https://other.test/users/gone", load)
		require.False(t, found)

		// A later caller's loader is never used, even one that would succeed
		account, found := memo.get("https://other.test/users/gone", func() (object.Account, bool) {
			loads++
			return object.Account{ID: "late"}, true
		})
		require.False(t, found)
		require.Equal(t, object.Account{}, account)
		require.Equal(t, 1, loads)
	})

	t.Run("each address has its own answer, the empty address included", func(t *testing.T) {
		memo := newAccountMemo()

		for _, url := range []string{"", "a", "b"} {
			account, _ := memo.get(url, func() (object.Account, bool) { return object.Account{ID: "id:" + url}, true })
			require.Equal(t, "id:"+url, account.ID)
		}

		require.Len(t, memo.items, 3)
	})

	t.Run("many callers at once", func(t *testing.T) {
		memo := newAccountMemo()
		var loads atomic.Int64
		var waitGroup sync.WaitGroup

		for worker := range 32 {
			waitGroup.Add(1)
			go func() {
				defer waitGroup.Done()
				url := strconv.Itoa(worker % 4)
				account, found := memo.get(url, func() (object.Account, bool) {
					loads.Add(1)
					return object.Account{ID: url}, true
				})

				// Not require: this is not the test goroutine
				if !found || account.ID != url {
					t.Errorf("worker %d got %q", worker, account.ID)
				}
			}()
		}

		waitGroup.Wait()
		require.Equal(t, int64(4), loads.Load())
	})
}

// FuzzMapDocumentToTags asserts every kept tag is a hashtag with a name and an address
func FuzzMapDocumentToTags(f *testing.F) {

	f.Add("Hashtag", "#golang", "https://other.test/tags/golang", "")
	f.Add("Hashtag", "#", "", "https://other.test/tags/byid")
	f.Add("Mention", "@x", "x", "")
	f.Add("Hashtag", "\xff", "\xff", "\xff")
	f.Add("Hashtag", "0\r", "0", "0")

	f.Fuzz(func(t *testing.T, tagType string, name string, href string, id string) {

		tags := mapDocumentToTags(m0Document(map[string]any{
			"type": "Note",
			"tag":  []any{map[string]any{"type": tagType, "name": name, "href": href, "id": id}},
		}))

		require.LessOrEqual(t, len(tags), 1)

		for _, tag := range tags {
			require.Equal(t, "Hashtag", tagType)
			require.NotEmpty(t, tag.Name)
			require.NotEmpty(t, tag.URL)

		}
	})
}

// FuzzMapDocumentToMediaAttachments asserts every kept attachment has an ID, an address and a known type
func FuzzMapDocumentToMediaAttachments(f *testing.F) {

	f.Add("Image", "image/png", "https://other.test/1.png", "https://other.test/media/1", "alt", 640.0, 480.0)
	f.Add("Document", "video/mp4", "https://other.test/v.mp4", "", "", 0.0, -1.0)
	f.Add("Link", "", "https://other.test/page", "", "", 1e300, 1e300)
	f.Add("Audio", "\xff", "\xff", "\xff", "\xff", -0.0, 0.5)
	f.Add("Audio", "0", "0\r", "0", "0", 0.0, -33.5)

	f.Fuzz(func(t *testing.T, objectType string, mediaType string, url string, id string, name string, width float64, height float64) {

		media := mapDocumentToMediaAttachments(m0Document(map[string]any{
			"type": "Note",
			"attachment": []any{map[string]any{
				"type": objectType, "mediaType": mediaType, "url": url, "id": id, "name": name, "width": width, "height": height,
			}},
		}))

		require.LessOrEqual(t, len(media), 1)

		for _, attachment := range media {
			require.NotEmpty(t, attachment.ID)
			require.NotEmpty(t, attachment.URL)
			require.Contains(t, []string{"image", "video", "audio"}, attachment.Type)
			require.NotNil(t, attachment.Meta)

			// Only an image is its own preview
			if attachment.Type == "image" {
				require.Equal(t, attachment.URL, attachment.PreviewURL)
			} else {
				require.Equal(t, "", attachment.PreviewURL)
			}
		}
	})
}

// TestTimelines runs every timeline handler, and the conversions under them, against one site
func TestTimelines(t *testing.T) {

	site := m0NewSite(t)

	t.Run("Public", func(t *testing.T) { m0TestTimelinePublic(t, site) })
	t.Run("Home", func(t *testing.T) { m0TestTimelineHome(t, site) })
	t.Run("List", func(t *testing.T) { m0TestTimelineList(t, site) })
	t.Run("Boosts", func(t *testing.T) { m0TestTimelineBoosts(t, site) })
	t.Run("NewsItemToStatus", func(t *testing.T) { m0TestNewsItemToStatus(t, site) })
	t.Run("Cursors", func(t *testing.T) { m0TestTimelineCursors(t, site) })
}

// m0TestTimelinePublic covers the public timeline of posts made on this server
func m0TestTimelinePublic(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	handler := GetTimeline_Public(site.server)

	t.Run("a remote-only timeline is empty, and reads nothing", func(t *testing.T) {

		// No factory is needed, because the request is answered before the host is looked up
		statuses, pageInfo, err := GetTimeline_Public(nil)(model.Authorization{}, txn.GetTimeline_Public{Host: m0UnknownHost, Remote: true})
		require.NoError(t, err)
		require.Equal(t, []object.Status{}, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("a host this server does not serve", func(t *testing.T) {
		statuses, _, err := handler(model.Authorization{}, txn.GetTimeline_Public{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
		require.Nil(t, statuses)
	})

	t.Run("a failing database", func(t *testing.T) {
		statuses, pageInfo, err := GetTimeline_Public(broken.server)(model.Authorization{}, txn.GetTimeline_Public{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Querying public posts", derp.Message(err))
		require.Nil(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	t.Run("no posts yet", func(t *testing.T) {
		statuses, pageInfo, err := handler(model.Authorization{}, txn.GetTimeline_Public{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// Two Users post, oldest first
	alice, aliceAuth := site.user(t, "publicalice")
	_, bobAuth := site.user(t, "publicbob")

	posts := []object.Status{
		site.post(t, aliceAuth, "first post"),
		site.post(t, bobAuth, "second post"),
		site.post(t, aliceAuth, "third post"),
		site.post(t, aliceAuth, "fourth post"),
	}

	// createDate returns the paging value of one post, which is its Stream's create date
	createDate := func(status object.Status) string {
		streamID, err := primitive.ObjectIDFromHex(status.ID)
		require.NoError(t, err)

		stream := model.NewStream()
		require.NoError(t, site.factory.Stream().LoadByID(site.session(t), streamID, &stream))
		return strconv.FormatInt(stream.CreateDate, 10)
	}

	// check asks for one page as an anonymous caller, and confirms which posts come back by index
	check := func(name string, transaction txn.GetTimeline_Public, want ...int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			transaction.Host = site.host
			statuses, pageInfo, err := handler(model.Authorization{}, transaction)
			require.NoError(t, err)

			wantIDs := make([]string, len(want))
			for index, post := range want {
				wantIDs[index] = posts[post].ID
			}

			require.Equal(t, wantIDs, m0StatusIDs(statuses))

			if len(want) == 0 {
				require.Equal(t, toot.PageInfo{}, pageInfo)
				return
			}

			require.Equal(t, createDate(posts[want[0]]), pageInfo.MinID)
			require.Equal(t, createDate(posts[want[len(want)-1]]), pageInfo.MaxID)
		})
	}

	check("everyone's posts, newest first", txn.GetTimeline_Public{}, 3, 2, 1, 0)
	check("the local flag changes nothing", txn.GetTimeline_Public{Local: true}, 3, 2, 1, 0)
	check("a limit", txn.GetTimeline_Public{Limit: 2}, 3, 2)
	check("older than a create date", txn.GetTimeline_Public{MaxID: createDate(posts[2])}, 1, 0)
	check("older than a post, named by its ID", txn.GetTimeline_Public{MaxID: posts[2].ID}, 1, 0)
	check("newer than a post, named by its ID", txn.GetTimeline_Public{MinID: posts[1].ID}, 3, 2)
	check("since a post, named by its ID", txn.GetTimeline_Public{SinceID: posts[2].ID}, 3)
	check("a cursor that names no post is ignored", txn.GetTimeline_Public{MaxID: primitive.NewObjectID().Hex(), MinID: "garbage"}, 3, 2, 1, 0)
	check("only posts with media, when none have any", txn.GetTimeline_Public{OnlyMedia: true})
	check("only posts with media, read a page at a time until the posts run out", txn.GetTimeline_Public{OnlyMedia: true, Limit: 1})

	t.Run("each status is the post itself", func(t *testing.T) {
		statuses, _, err := handler(aliceAuth, txn.GetTimeline_Public{Host: site.host, Limit: 1})
		require.NoError(t, err)
		require.Len(t, statuses, 1)

		require.Equal(t, posts[3].ID, statuses[0].ID)
		require.Equal(t, "<p>fourth post</p>", statuses[0].Content)
		require.Equal(t, "public", statuses[0].Visibility)
		require.Equal(t, alice.UserID.Hex(), statuses[0].Account.ID)
		require.Equal(t, "publicalice", statuses[0].Account.Username)
		require.False(t, statuses[0].Favourited)
		require.False(t, statuses[0].Bookmarked)
	})
}

// m0TestTimelineHome covers the home timeline, which is the caller's own news feed
func m0TestTimelineHome(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	handler := GetTimeline_Home(site.server)

	_, alice := site.user(t, "homealice")
	_, bob := site.user(t, "homebob")

	t.Run("a host this server does not serve", func(t *testing.T) {
		statuses, _, err := handler(alice, txn.GetTimeline_Home{Host: m0UnknownHost})
		m0RequireMisdirected(t, err)
		require.Nil(t, statuses)
	})

	t.Run("a failing database", func(t *testing.T) {
		statuses, _, err := GetTimeline_Home(broken.server)(alice, txn.GetTimeline_Home{Host: broken.host})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Retrieving newsItems", derp.Message(err))
		require.Nil(t, statuses)
	})

	t.Run("an empty feed", func(t *testing.T) {
		statuses, pageInfo, err := handler(alice, txn.GetTimeline_Home{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)
	})

	// Ada writes four notes that reach Alice's feed, and one that reaches Bob's
	ada := site.actor(t, "homeada")

	items := make([]model.NewsItem, 4)
	for index := range items {
		note := site.note(t, "home"+strconv.Itoa(index), ada, "<p>note "+strconv.Itoa(index)+"</p>", nil)
		items[index] = site.newsItem(t, alice.UserID, note, ada, int64(1000+index), nil)
	}

	bobsItem := site.newsItem(t, bob.UserID, site.note(t, "homebob", ada, "<p>for bob</p>", nil), ada, 1002, nil)

	// check asks for one page of Alice's feed, and confirms which items come back by index
	check := func(name string, transaction txn.GetTimeline_Home, want ...int) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			transaction.Host = site.host
			statuses, pageInfo, err := handler(alice, transaction)
			require.NoError(t, err)

			wantIDs := make([]string, len(want))
			for index, item := range want {
				wantIDs[index] = items[item].NewsItemID.Hex()
			}

			require.Equal(t, wantIDs, m0StatusIDs(statuses))

			if len(want) == 0 {
				require.Equal(t, toot.PageInfo{}, pageInfo)
				return
			}

			require.Equal(t, strconv.FormatInt(items[want[0]].Rank, 10), pageInfo.MinID)
			require.Equal(t, strconv.FormatInt(items[want[len(want)-1]].Rank, 10), pageInfo.MaxID)
		})
	}

	check("the whole feed, highest rank first", txn.GetTimeline_Home{}, 3, 2, 1, 0)
	check("a limit", txn.GetTimeline_Home{Limit: 1}, 3)
	check("older than a rank", txn.GetTimeline_Home{MaxID: "1002"}, 1, 0)
	check("older than an item, named by its ID", txn.GetTimeline_Home{MaxID: items[2].NewsItemID.Hex()}, 1, 0)
	check("newer than an item, named by its ID", txn.GetTimeline_Home{MinID: items[1].NewsItemID.Hex()}, 3, 2)
	check("since an item, named by its ID", txn.GetTimeline_Home{SinceID: items[2].NewsItemID.Hex()}, 3)
	check("another User's item is not a cursor", txn.GetTimeline_Home{MaxID: bobsItem.NewsItemID.Hex()}, 3, 2, 1, 0)
	check("past the oldest item", txn.GetTimeline_Home{MaxID: "1000"})

	t.Run("each status is built from the post and its author", func(t *testing.T) {
		statuses, _, err := handler(alice, txn.GetTimeline_Home{Host: site.host, Limit: 1})
		require.NoError(t, err)
		require.Len(t, statuses, 1)

		status := statuses[0]
		require.Equal(t, items[3].NewsItemID.Hex(), status.ID)
		require.Equal(t, "https://other.test/notes/home3", status.URI)
		require.Equal(t, "<p>note 3</p>", status.Content)
		require.Equal(t, "public", status.Visibility)
		require.Equal(t, model.MastodonDate(time.Unix(1003, 0)), status.CreatedAt)
		require.Equal(t, model.EncodeRemoteAccountID(ada), status.Account.ID)
		require.Equal(t, "homeada", status.Account.Username)
		require.Equal(t, "homeada@other.test", status.Account.Acct)
		require.Equal(t, "Homeada", status.Account.DisplayName)
		require.Nil(t, status.Reblog)
		require.Empty(t, status.MediaAttachments)
		require.Empty(t, status.Tags)
		require.Empty(t, status.Mentions)
		require.Equal(t, "", status.SpoilerText)
		require.False(t, status.Sensitive)
		require.Equal(t, "", status.InReplyToID)
		require.Nil(t, status.Card)
	})

	t.Run("another User sees only their own feed", func(t *testing.T) {
		statuses, _, err := handler(bob, txn.GetTimeline_Home{Host: site.host})
		require.NoError(t, err)
		require.Equal(t, []string{bobsItem.NewsItemID.Hex()}, m0StatusIDs(statuses))
	})

	t.Run("an anonymous caller has no feed", func(t *testing.T) {
		statuses, _, err := handler(model.Authorization{}, txn.GetTimeline_Home{Host: site.host})
		require.NoError(t, err)
		require.Empty(t, statuses)
	})
}

// m0TestTimelineList covers a list's timeline, which is the news feed filtered to one Folder
func m0TestTimelineList(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	handler := GetTimeline_List(site.server)

	_, alice := site.user(t, "listalice")
	_, bob := site.user(t, "listbob")
	ada := site.actor(t, "listada")

	folderID := primitive.NewObjectID()
	inFolder := func(newsItem *model.NewsItem) { newsItem.FolderID = folderID }

	first := site.newsItem(t, alice.UserID, site.note(t, "list1", ada, "<p>one</p>", nil), ada, 2001, inFolder)
	second := site.newsItem(t, alice.UserID, site.note(t, "list2", ada, "<p>two</p>", nil), ada, 2002, inFolder)
	site.newsItem(t, alice.UserID, site.note(t, "list3", ada, "<p>elsewhere</p>", nil), ada, 2003, nil)

	t.Run("a list ID that is not an ID is refused before anything else", func(t *testing.T) {
		for _, listID := range []string{"", "not-hex", "zzzzzzzzzzzzzzzzzzzzzzzz", folderID.Hex() + "0"} {
			statuses, _, err := handler(alice, txn.GetTimeline_List{Host: m0UnknownHost, ListID: listID})
			require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err), "%q is reported as a server error", listID)
			require.Equal(t, "Invalid ListID", derp.Message(err))
			require.Nil(t, statuses)
		}
	})

	t.Run("a host this server does not serve", func(t *testing.T) {
		_, _, err := handler(alice, txn.GetTimeline_List{Host: m0UnknownHost, ListID: folderID.Hex()})
		m0RequireMisdirected(t, err)
	})

	t.Run("a failing database", func(t *testing.T) {
		_, _, err := GetTimeline_List(broken.server)(alice, txn.GetTimeline_List{Host: broken.host, ListID: folderID.Hex()})
		require.Equal(t, http.StatusInternalServerError, derp.ErrorCode(err))
		require.Equal(t, "Retrieving newsItems", derp.Message(err))
	})

	t.Run("only the items filed in the list, highest rank first", func(t *testing.T) {
		statuses, pageInfo, err := handler(alice, txn.GetTimeline_List{Host: site.host, ListID: folderID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []string{second.NewsItemID.Hex(), first.NewsItemID.Hex()}, m0StatusIDs(statuses))
		require.Equal(t, toot.PageInfo{MinID: "2002", MaxID: "2001"}, pageInfo)
	})

	t.Run("limits and cursors", func(t *testing.T) {
		statuses, _, err := handler(alice, txn.GetTimeline_List{Host: site.host, ListID: folderID.Hex(), Limit: 1})
		require.NoError(t, err)
		require.Equal(t, []string{second.NewsItemID.Hex()}, m0StatusIDs(statuses))

		statuses, _, err = handler(alice, txn.GetTimeline_List{Host: site.host, ListID: folderID.Hex(), MaxID: second.NewsItemID.Hex()})
		require.NoError(t, err)
		require.Equal(t, []string{first.NewsItemID.Hex()}, m0StatusIDs(statuses))

		statuses, _, err = handler(alice, txn.GetTimeline_List{Host: site.host, ListID: folderID.Hex(), MinID: "2001"})
		require.NoError(t, err)
		require.Equal(t, []string{second.NewsItemID.Hex()}, m0StatusIDs(statuses))
	})

	t.Run("a list that does not exist, or belongs to someone else, is empty", func(t *testing.T) {
		statuses, pageInfo, err := handler(alice, txn.GetTimeline_List{Host: site.host, ListID: primitive.NewObjectID().Hex()})
		require.NoError(t, err)
		require.Empty(t, statuses)
		require.Equal(t, toot.PageInfo{}, pageInfo)

		statuses, _, err = handler(bob, txn.GetTimeline_List{Host: site.host, ListID: folderID.Hex()})
		require.NoError(t, err)
		require.Empty(t, statuses)
	})
}

// m0TestTimelineBoosts covers a boosted post, which becomes the booster's own status around the original
func m0TestTimelineBoosts(t *testing.T, site *m0Site) {

	_, alice := site.user(t, "boostalice")

	author := site.actor(t, "boostauthor")
	booster := site.actor(t, "boostbooster")
	note := site.note(t, "boosted", author, "<p>worth sharing</p>", nil)

	boosted := site.newsItem(t, alice.UserID, note, booster, 3001, func(newsItem *model.NewsItem) {
		newsItem.Origin.Type = model.OriginTypeAnnounce
	})

	// A plain post from the same author, lower in the feed
	plain := site.newsItem(t, alice.UserID, site.note(t, "unboosted", author, "<p>plain</p>", nil), author, 3000, nil)

	t.Run("the home timeline wraps the boost", func(t *testing.T) {
		statuses, _, err := GetTimeline_Home(site.server)(alice, txn.GetTimeline_Home{Host: site.host})
		require.NoError(t, err)
		require.Len(t, statuses, 2)

		wrapper := statuses[0]
		require.Equal(t, "b"+boosted.NewsItemID.Hex(), wrapper.ID, "the wrapper has an ID of its own")
		require.Equal(t, note+"#announce", wrapper.URI)
		require.Equal(t, note+"#announce", wrapper.URL)
		require.Equal(t, model.EncodeRemoteAccountID(booster), wrapper.Account.ID)
		require.Equal(t, "boostbooster", wrapper.Account.Username)
		require.Equal(t, "", wrapper.Content, "the wrapper has no text of its own")
		require.False(t, wrapper.Favourited)
		require.False(t, wrapper.Reblogged)

		require.NotNil(t, wrapper.Reblog)
		require.Equal(t, boosted.NewsItemID.Hex(), wrapper.Reblog.ID, "actions are sent to the inner post")
		require.Equal(t, note, wrapper.Reblog.URI)
		require.Equal(t, "<p>worth sharing</p>", wrapper.Reblog.Content)
		require.Equal(t, model.EncodeRemoteAccountID(author), wrapper.Reblog.Account.ID)
		require.Equal(t, "boostauthor", wrapper.Reblog.Account.Username)

		require.Equal(t, plain.NewsItemID.Hex(), statuses[1].ID)
		require.Nil(t, statuses[1].Reblog)
	})

	t.Run("newsItemsToPosts returns the post itself, with no wrapper", func(t *testing.T) {
		posts := newsItemsToPosts(site.factory, site.session(t), alice, []model.NewsItem{boosted, plain})
		require.Len(t, posts, 2)
		require.Equal(t, boosted.NewsItemID.Hex(), posts[0].ID)
		require.Equal(t, model.EncodeRemoteAccountID(author), posts[0].Account.ID)
		require.Nil(t, posts[0].Reblog)
		require.Equal(t, plain.NewsItemID.Hex(), posts[1].ID)
	})

	t.Run("no items gives empty lists", func(t *testing.T) {
		require.Empty(t, newsItemsToToots(site.factory, site.session(t), alice, nil))
		require.Empty(t, newsItemsToPosts(site.factory, site.session(t), alice, nil))

		statuses, boosters := newsItemsToStatuses(site.factory, site.session(t), alice, []model.NewsItem{})
		require.Empty(t, statuses)
		require.Empty(t, boosters)
	})

	t.Run("more items than run at once keep their order", func(t *testing.T) {
		items := make([]model.NewsItem, 40)
		want := make([]string, 40)

		for index := range items {
			items[index] = model.NewNewsItem()
			items[index].URL = "unreadable " + strconv.Itoa(index)
			want[index] = items[index].NewsItemID.Hex()
		}

		require.Equal(t, want, m0StatusIDs(newsItemsToToots(site.factory, site.session(t), alice, items)))
	})
}

// m0TestNewsItemToStatus covers every branch of the conversion, reading documents from a map
func m0TestNewsItemToStatus(t *testing.T, site *m0Site) {

	const author = "https://other.test/users/author"
	const booster = "https://other.test/users/booster"
	const post = "https://other.test/notes/converted"

	// person returns an actor document
	person := func(id string, username string) map[string]any {
		return map[string]any{"id": id, "type": "Person", "preferredUsername": username, "name": "Name of " + username, "url": id}
	}

	// convert builds one NewsItem's status from these documents
	convert := func(documents map[string]map[string]any, origin model.OriginLink) (object.Status, *object.Account) {
		client := &fakeClient{documents: documents}

		newsItem := model.NewNewsItem()
		newsItem.URL = post
		newsItem.Origin = origin
		newsItem.PublishDate = 4000

		return newsItemToStatus(client, site.factory, site.session(t), newAccountMemo(), newsItem)
	}

	t.Run("nothing can be read: the placeholder from the NewsItem", func(t *testing.T) {
		status, boostedBy := convert(nil, model.OriginLink{Type: model.OriginTypePrimary, URL: author, Label: "Stored Label", IconURL: "https://other.test/stored.png"})

		require.Nil(t, boostedBy)
		require.Equal(t, post, status.URI)
		require.Equal(t, "", status.Content)
		require.Equal(t, model.EncodeRemoteAccountID(author), status.Account.ID)
		require.Equal(t, "Stored Label", status.Account.DisplayName)
		require.Equal(t, "https://other.test/stored.png", status.Account.Avatar)
		require.Equal(t, "author@other.test", status.Account.Acct)
		require.NotNil(t, status.MediaAttachments, "an empty array, never null")
		require.Empty(t, status.MediaAttachments)
		require.Nil(t, status.Tags)
	})

	t.Run("the author can be read but the post cannot", func(t *testing.T) {
		status, boostedBy := convert(map[string]map[string]any{author: person(author, "author")}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: author})

		require.Nil(t, boostedBy)
		require.Equal(t, "Name of author", status.Account.DisplayName)
		require.Equal(t, "", status.Content)
	})

	t.Run("every part of a post", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			author: person(author, "author"),
			post: {
				"id":           post,
				"type":         "Note",
				"attributedTo": author,
				"summary":      "A warning",
				"content":      "<p>Hello #golang from @friend :wave:</p>",
				"updated":      "2022-01-02T03:04:05Z",
				"to":           []any{author + "/followers"},
				"likes":        map[string]any{"type": "Collection", "totalItems": 7},
				"shares":       map[string]any{"type": "Collection", "totalItems": 3},
				"inReplyTo":    "https://other.test/notes/parent",
				"attachment":   []any{map[string]any{"type": "Image", "url": "https://other.test/pic.png", "width": 2, "height": 1}},
				"tag": []any{
					map[string]any{"type": "Hashtag", "name": "#golang", "href": "https://other.test/tags/golang"},
					map[string]any{"type": "Mention", "name": "@friend", "href": "https://other.test/users/friend"},
					map[string]any{"type": "Emoji", "name": ":wave:", "icon": map[string]any{"url": "https://other.test/wave.png"}},
				},
			},
		}, model.OriginLink{Type: model.OriginTypePrimary, URL: author})

		require.Nil(t, boostedBy, "a post that was not boosted has no booster")
		require.Equal(t, "Name of author", status.Account.DisplayName)
		require.Equal(t, "A warning", status.SpoilerText)
		require.True(t, status.Sensitive)
		require.Equal(t, 7, status.FavouritesCount)
		require.Equal(t, 3, status.ReblogsCount)
		require.Equal(t, "2022-01-02T03:04:05.000Z", status.EditedAt)
		require.Equal(t, "private", status.Visibility, "addressed only to a followers collection")
		require.Empty(t, status.Filtered)
		require.Nil(t, status.Card)

		require.Len(t, status.MediaAttachments, 1)
		require.Equal(t, "https://other.test/pic.png", status.MediaAttachments[0].URL)

		require.Equal(t, []object.StatusTag{{Name: "golang", URL: "https://other.test/tags/golang"}}, []object.StatusTag(status.Tags))
		require.Equal(t, []object.CustomEmoji{{ShortCode: "wave", URL: "https://other.test/wave.png", StaticURL: "https://other.test/wave.png"}}, []object.CustomEmoji(status.Emojis))

		require.Len(t, status.Mentions, 1)
		require.Equal(t, "friend@other.test", status.Mentions[0].Acct)

		// The parent cannot be read, so only its status ID is known
		require.Equal(t, model.EncodeRemoteStatusID("https://other.test/notes/parent"), status.InReplyToID)
		require.Equal(t, "", status.InReplyToAccountID)

		require.Equal(t, "<p>Hello #golang from @friend :wave:</p>", status.Content, "a hashtag the author did not link stays plain text")
	})

	t.Run("an article is shown as a title, teaser and card", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			author: person(author, "author"),
			post: {
				"id":           post,
				"type":         "Article",
				"attributedTo": author,
				"name":         "The Title",
				"summary":      "The teaser",
				"content":      "<p>The whole article</p>",
			},
		}, model.OriginLink{Type: model.OriginTypePrimary, URL: author})

		require.Nil(t, boostedBy)
		require.Equal(t, "", status.SpoilerText, "an article's summary is never a content warning")
		require.False(t, status.Sensitive)
		require.Equal(t, `<p><a href="`+post+`" rel="nofollow noopener noreferrer">The Title</a></p><p>The teaser</p>`, status.Content)
		require.NotNil(t, status.Card)
		require.Equal(t, "The Title", status.Card.Title)
		require.Equal(t, []object.PreviewCardAuthor{{Name: "Name of author", URL: author}}, status.Card.Authors)
	})

	t.Run("a boost names its author, and hands back the booster", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			author:  person(author, "author"),
			booster: person(booster, "booster"),
			post:    {"id": post, "type": "Note", "attributedTo": author, "content": "<p>boosted</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster})

		require.NotNil(t, boostedBy)
		require.Equal(t, "Name of booster", boostedBy.DisplayName)
		require.Equal(t, "Name of author", status.Account.DisplayName)
		require.Equal(t, "<p>boosted</p>", status.Content)
	})

	t.Run("a boost whose author cannot be read names them by address", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			booster: person(booster, "booster"),
			post:    {"id": post, "type": "Note", "attributedTo": author, "content": "<p>boosted</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster})

		require.NotNil(t, boostedBy)
		require.Equal(t, "Name of booster", boostedBy.DisplayName)
		require.Equal(t, model.EncodeRemoteAccountID(author), status.Account.ID)
		require.Equal(t, "", status.Account.DisplayName)
		require.Equal(t, "author@other.test", status.Account.Acct)
	})

	t.Run("a boost whose booster cannot be read hands back the placeholder", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			author: person(author, "author"),
			post:   {"id": post, "type": "Note", "attributedTo": author, "content": "<p>boosted</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster, Label: "Stored Booster"})

		require.NotNil(t, boostedBy)
		require.Equal(t, "Stored Booster", boostedBy.DisplayName)
		require.Equal(t, "Name of author", status.Account.DisplayName)
	})

	t.Run("a boost of the booster's own post is not a boost", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			booster: person(booster, "booster"),
			post:    {"id": post, "type": "Note", "attributedTo": booster, "content": "<p>mine</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster})

		require.Nil(t, boostedBy)
		require.Equal(t, "Name of booster", status.Account.DisplayName)
	})

	t.Run("a boost of a post with no author is not a boost", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			booster: person(booster, "booster"),
			post:    {"id": post, "type": "Note", "content": "<p>anonymous</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster})

		require.Nil(t, boostedBy)
		require.Equal(t, "Name of booster", status.Account.DisplayName)
	})

	t.Run("a boost whose post names an actor instead of an author", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			author:  person(author, "author"),
			booster: person(booster, "booster"),
			post:    {"id": post, "type": "Note", "actor": author, "content": "<p>by actor</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster})

		require.NotNil(t, boostedBy)
		require.Equal(t, "Name of author", status.Account.DisplayName)
	})

	t.Run("a boosted article's card names the author, not the booster", func(t *testing.T) {

		status, boostedBy := convert(map[string]map[string]any{
			author:  person(author, "author"),
			booster: person(booster, "booster"),
			post:    {"id": post, "type": "Article", "attributedTo": author, "name": "Boosted Title", "content": "<p>text</p>"},
		}, model.OriginLink{Type: model.OriginTypeAnnounce, URL: booster})

		require.NotNil(t, boostedBy)
		require.NotNil(t, status.Card)
		require.Equal(t, "Name of author", status.Card.AuthorName)
		require.Equal(t, author, status.Card.AuthorURL)
		require.Equal(t, []object.PreviewCardAuthor{{Name: "Name of author", URL: author}}, status.Card.Authors)
	})

	t.Run("loadAccount", func(t *testing.T) {
		client := &fakeClient{documents: map[string]map[string]any{author: person(author, "author")}}

		account, found := loadAccount(client, site.factory, site.session(t), author)
		require.True(t, found)
		require.Equal(t, model.EncodeRemoteAccountID(author), account.ID)
		require.Equal(t, "author@other.test", account.Acct)

		account, found = loadAccount(client, site.factory, site.session(t), "https://other.test/users/missing")
		require.False(t, found)
		require.Equal(t, object.Account{}, account)

		_, found = loadAccount(client, site.factory, site.session(t), "")
		require.False(t, found)
	})
}

// m0TestTimelineCursors covers the two resolvers that turn a status ID into a paging value
func m0TestTimelineCursors(t *testing.T, site *m0Site) {

	broken := m0BrokenSite(t)
	_, alice := site.user(t, "cursoralice")
	_, bob := site.user(t, "cursorbob")

	t.Run("newsItemCursor", func(t *testing.T) {
		item := site.newsItem(t, alice.UserID, "https://other.test/notes/cursor", "https://other.test/users/x", 5001, nil)

		rank, found := newsItemCursor(site.factory, site.session(t), alice.UserID)(item.NewsItemID)
		require.True(t, found)
		require.Equal(t, int64(5001), rank)

		_, found = newsItemCursor(site.factory, site.session(t), bob.UserID)(item.NewsItemID)
		require.False(t, found, "another User's item")

		_, found = newsItemCursor(site.factory, site.session(t), alice.UserID)(primitive.NewObjectID())
		require.False(t, found)

		_, found = newsItemCursor(site.factory, site.session(t), alice.UserID)(primitive.NilObjectID)
		require.False(t, found)

		_, found = newsItemCursor(broken.factory, broken.session(t), alice.UserID)(item.NewsItemID)
		require.False(t, found, "a failing database resolves nothing")
	})

	t.Run("streamCursor", func(t *testing.T) {
		status := site.post(t, alice, "a post to page from")
		streamID, err := primitive.ObjectIDFromHex(status.ID)
		require.NoError(t, err)

		stream := model.NewStream()
		require.NoError(t, site.factory.Stream().LoadByID(site.session(t), streamID, &stream))

		createDate, found := streamCursor(site.factory, site.session(t))(streamID)
		require.True(t, found)
		require.Equal(t, stream.CreateDate, createDate)

		_, found = streamCursor(site.factory, site.session(t))(primitive.NewObjectID())
		require.False(t, found)

		_, found = streamCursor(broken.factory, broken.session(t))(streamID)
		require.False(t, found, "a failing database resolves nothing")
	})
}
