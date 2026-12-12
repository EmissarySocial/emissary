package build

import (
	"io"

	"github.com/EmissarySocial/emissary/model/step"
)

// Step is a single unit of work inside a build Pipeline
type Step interface {
	Get(Builder, io.Writer) PipelineBehavior
	Post(Builder, io.Writer) PipelineBehavior
}

// ExecutableStep uses an Step object to create a new action
func ExecutableStep(stepInfo step.Step) Step {

	// These actual action steps require access to more of the application than is available in the model package.
	// Model objects are only concerned with the data that they contain, and not with the actual building of that data.
	// So, we convert the model object into a "build step" that CAN access the building context.

	switch s := stepInfo.(type) { // NOSONAR - there is no clean way to handle this without a big switch statement.

	case step.AddEvent:
		return StepAddEvent(s)

	case step.AddModelObject:
		return StepAddModelObject(s)

	case step.AddStream:
		return StepAddStream(s)

	case step.AsConfirmation:
		return StepAsConfirmation(s)

	case step.AsModal:
		return StepAsModal(s)

	case step.AsTooltip:
		return StepAsTooltip(s)

	case step.CacheURL:
		return StepCacheURL(s)

	case step.Delete:
		return StepDelete(s)

	case step.DeleteArchive:
		return StepDeleteArchive(s)

	case step.DeleteAttachments:
		return StepDeleteAttachments(s)

	case step.Dump:
		return StepDump(s)

	case step.EditAttachments:
		return StepEditAttachments(s)

	case step.EditConnection:
		return StepEditConnection(s)

	case step.EditContent:
		return StepEditContent(s)

	case step.EditModelObject:
		return StepEditModelObject(s)

	case step.EditRegistration:
		return StepEditRegistration(s)

	case step.EditWidget:
		return StepEditWidget(s)

	case step.ForwardTo:
		return StepForwardTo(s)

	case step.GetArchive:
		return StepGetArchive(s)

	case step.Halt:
		return StepHalt(s)

	case step.IfCondition:
		return StepIfCondition(s)

	case step.Include:
		return StepInclude(s)

	case step.InlineError:
		return StepInlineError(s)

	case step.InlineSaveButton:
		return StepInlineSaveButton(s)

	case step.InlineSuccess:
		return StepInlineSuccess(s)

	case step.MakeArchive:
		return StepMakeArchive(s)

	case step.MarkFolderRead:
		return StepMarkFolderRead(s)

	case step.MarkNotificationsRead:
		return StepMarkNotificationsRead(s)

	case step.ProcessContent:
		return StepProcessContent(s)

	case step.ProcessTags:
		return StepProcessTags(s)

	case step.RedirectTo:
		return StepRedirectTo(s)

	case step.ReloadPage:
		return StepReloadPage(s)

	case step.RefreshPage:
		return StepRefreshPage(s)

	case step.RemoveEvent:
		return StepRemoveEvent(s)

	case step.Require:
		return StepRequire(s)

	case step.RequirePassword:
		return StepRequirePassword(s)

	case step.Save:
		return StepSave(s)

	case step.SaveAndPublish:
		return StepSaveAndPublish(s)

	case step.ScheduleDelete:
		return StepScheduleDelete(s)

	case step.SearchIndex:
		return StepSearchIndex(s)

	case step.ReadForm:
		return StepReadForm(s)

	case step.SendEmail:
		return StepSendEmail(s)

	case step.SetCircleSharing:
		return StepSetCircleSharing(s)

	case step.SetData:
		return StepSetData(s)

	case step.SetFramePolicy:
		return StepSetFramePolicy(s)

	case step.SetHeader:
		return StepSetHeader(s)

	case step.SetPassword:
		return StepSetPassword(s)

	case step.SetPrivileges:
		return StepSetPrivileges(s)

	case step.SetQueryParam:
		return StepSetQueryParam(s)

	case step.SetResponse:
		return StepSetResponse(s)

	case step.SetRenderData:
		return StepSetRenderData(s)

	case step.SetSharing:
		return StepSetSharing(s)

	case step.SetSimpleSharing:
		return StepSetSimpleSharing(s)

	case step.SetState:
		return StepSetState(s)

	case step.SetThumbnail:
		return StepSetThumbnail(s)

	case step.ShareReplyPolicy:
		return StepShareReplyPolicy(s)

	case step.Sleep:
		return StepSleep(s)

	case step.Sort:
		return StepSort(s)

	case step.SortWidgets:
		return StepSortWidgets(s)

	case step.StartupComplete:
		return StepStartupComplete(s)

	case step.StartupCreateGroups:
		return StepStartupCreateGroups(s)

	case step.StartupCreateStreams:
		return StepStartupCreateStreams(s)

	case step.StartupSaveTask:
		return StepStartupSaveTask(s)

	case step.StreamPromoteDraft:
		return StepStreamPromoteDraft(s)

	case step.TableEditor:
		return StepTableEditor(s)

	case step.Switch:
		return StepSwitch(s)

	case step.TriggerEvent:
		return StepTriggerEvent(s)

	case step.UnPublish:
		return StepUnPublish(s)

	case step.UploadAttachments:
		return StepUploadAttachments(s)

	case step.ViewAttachment:
		return StepViewAttachment(s)

	case step.ViewCSS:
		return StepViewCSS(s)

	case step.ViewFeed:
		return StepViewFeed(s)

	case step.ViewHTML:
		return StepViewHTML(s)

	case step.ViewJSON:
		return StepViewJSON(s)

	case step.WithAnnotation:
		return StepWithAnnotation(s)

	case step.WithAttachment:
		return StepWithAttachment(s)

	case step.WithChildren:
		return StepWithChildren(s)

	case step.WithCircle:
		return StepWithCircle(s)

	case step.WithCollectionItem:
		return StepWithCollectionItem(s)

	case step.WithDraft:
		return StepWithDraft(s)

	case step.WithFolder:
		return StepWithFolder(s)

	case step.WithFollower:
		return StepWithFollower(s)

	case step.WithFollowing:
		return StepWithFollowing(s)

	case step.WithImport:
		return StepWithImport(s)

	case step.WithKeyPackage:
		return StepWithKeyPackage(s)

	case step.WithMerchantAccount:
		return StepWithMerchantAccount(s)

	case step.WithUserConnection:
		return StepWithUserConnection(s)

	case step.WithMessage:
		return StepWithMessage(s)

	case step.WithNextSibling:
		return StepWithNextSibling(s)

	case step.WithNotification:
		return StepWithNotification(s)

	case step.WithOAuthToken:
		return StepWithOAuthToken(s)

	case step.WithParent:
		return StepWithParent(s)

	case step.WithPrevSibling:
		return StepWithPrevSibling(s)

	case step.WithPrivilege:
		return StepWithPrivilege(s)

	case step.WithResponse:
		return StepWithResponse(s)

	case step.WithRule:
		return StepWithRule(s)

	case step.WithStreamSource:
		return StepWithStreamSource(s)

	}

	return StepError{Original: stepInfo}
}
