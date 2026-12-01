package service

import "context"

// RecheckOpenAIOAuth429RetryAccount revalidates a held account before retrying.
// 2026-12-01: OAuth 429 retries hold the original concurrency slot instead of
// reentering selection. Read the database even without scheduler snapshots so
// an administrator's disable/group/model/quota change still stops the retry.
// This method never clears cooldowns and never acquires a second account slot.
func (s *OpenAIGatewayService) RecheckOpenAIOAuth429RetryAccount(
	ctx context.Context, account *Account, groupID *int64, platform, model string,
	requireCompact bool, capability OpenAIEndpointCapability, transport OpenAIUpstreamTransport,
	imageCapabilities ...OpenAIImagesCapability,
) *Account {
	if s == nil || ctx == nil || ctx.Err() != nil || !isOpenAIOAuthAccount(account) || s.accountRepo == nil {
		return nil
	}
	latest, err := s.accountRepo.GetByID(ctx, account.ID)
	if err != nil || latest == nil || latest.ID != account.ID || !isOpenAIOAuthAccount(latest) {
		return nil
	}
	ctx = s.withOpenAIQuotaAutoPauseContext(ctx)
	var imageCapability OpenAIImagesCapability
	if len(imageCapabilities) > 0 {
		imageCapability = imageCapabilities[0]
	}
	if !s.openAIAccountMatchesSchedulingGroup(latest, groupID) ||
		(s.openAIGroupRequiresPrivacySet(ctx, groupID) && !latest.IsPrivacySet()) ||
		!isOpenAICompatibleAccountEligibleForRequest(ctx, latest, platform, model, requireCompact, capability) ||
		!parentHealthyForShadow(latest, s.parentAccountLookup(ctx)) ||
		s.isOpenAIAccountRequestRuntimeBlocked(latest, model) ||
		s.isOpenAIAccountBlockedBySchedulingThreshold(ctx, latest) ||
		s.isOpenAIProxyStreamQuarantined(ctx, latest) ||
		!accountSupportsOpenAICapabilities(latest, capability, imageCapability) ||
		!s.isOpenAIAccountTransportCompatible(latest, transport) {
		return nil
	}
	if s.needsUpstreamChannelRestrictionCheck(ctx, groupID) &&
		s.isUpstreamModelRestrictedByChannel(ctx, *groupID, latest, model, requireCompact) {
		return nil
	}
	if ctx.Err() != nil {
		return nil
	}
	return latest
}
