package bot

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/bwmarrin/discordgo"
)

// RequiredPermissions is the permission bitmask vsmonitor needs: View Channel,
// Send Messages and Embed Links. Editing its own message needs nothing extra.
const RequiredPermissions = 1024 | 2048 | 16384 // 19456

// InviteURL builds the OAuth2 URL that adds this bot to a Discord server.
//
// A bot's user ID is also its application ID, so the link can be produced from
// whatever the token authenticates as — no separate configuration needed.
//
// The applications.commands scope is what makes /vs available; without it the
// bot can post but its slash commands never appear.
func InviteURL(applicationID string) string {
	return fmt.Sprintf(
		"https://discord.com/api/oauth2/authorize?client_id=%s&permissions=%d&scope=bot%%20applications.commands",
		applicationID, RequiredPermissions,
	)
}

// noGuildsHelp explains that the bot has not been added anywhere yet.
func noGuildsHelp(applicationID string) string {
	return fmt.Sprintf(`the bot has not been added to any Discord server

Invite it with this link, then use /%s add in the channel where you want the
status messages to appear:

    %s`, CommandName, InviteURL(applicationID))
}

// restError extracts a Discord REST error, if err is one.
func restError(err error) (*discordgo.RESTError, bool) {
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) {
		return restErr, true
	}
	return nil, false
}

func statusCode(err error) int {
	if restErr, ok := restError(err); ok && restErr.Response != nil {
		return restErr.Response.StatusCode
	}
	return 0
}

func errorCode(err error) int {
	if restErr, ok := restError(err); ok && restErr.Message != nil {
		return restErr.Message.Code
	}
	return 0
}

// isUnauthorized reports whether Discord rejected the token itself. An invite
// link cannot fix this.
func isUnauthorized(err error) bool {
	return statusCode(err) == http.StatusUnauthorized
}

// isAccessDenied reports whether the bot is authenticated but cannot see the
// channel — almost always because it has not been invited to the server, or
// was removed from it.
func isAccessDenied(err error) bool {
	switch errorCode(err) {
	case discordgo.ErrCodeMissingAccess, discordgo.ErrCodeUnknownChannel, discordgo.ErrCodeMissingPermissions:
		return true
	}

	switch statusCode(err) {
	case http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return false
}

// accessHelp explains an access failure and how to fix it.
func accessHelp(applicationID, channelID string) string {
	return fmt.Sprintf(`the bot cannot post to channel %s

This usually means the bot has not been added to the Discord server, or was
removed from it. Invite it with this link, then it will start posting:

    %s

If the bot is already in the server, check that:
  - channel_id is correct (right-click the channel -> Copy Channel ID)
  - the bot can View Channel, Send Messages and Embed Links there`,
		channelID, InviteURL(applicationID))
}
