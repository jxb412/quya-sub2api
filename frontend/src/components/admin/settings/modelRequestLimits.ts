import type { ModelRequestLimit } from "@/api/admin/settings";

export const MAX_MODEL_REQUEST_LIMITS = 50;

type Result =
  | { rules: ModelRequestLimit[] | undefined }
  | { error: string; params: Record<string, string | number> };

export function normalizeModelRequestLimits(input?: ModelRequestLimit[]): Result {
  if (!Array.isArray(input)) return { rules: undefined };
  if (input.length > MAX_MODEL_REQUEST_LIMITS) {
    return { error: "tooManyRules", params: { max: MAX_MODEL_REQUEST_LIMITS } };
  }

  const ids = new Set<string>();
  const modelsSeen = new Set<string>();
  const encoder = new TextEncoder();
  const rules: ModelRequestLimit[] = [];
  for (const [i, rule] of input.entries()) {
    const params = { index: i + 1 };
    if (!/^[a-zA-Z0-9_-]{1,64}$/.test(rule.id) || ids.has(rule.id)) {
      return { error: "invalidId", params };
    }
    ids.add(rule.id);
    const { window_seconds, max_requests } = rule;
    if (!Number.isInteger(window_seconds) || window_seconds < 1 || window_seconds > 3600) {
      return { error: "invalidWindow", params };
    }
    if (!Number.isInteger(max_requests) || max_requests < 1 || max_requests > 10000) {
      return { error: "invalidCount", params };
    }
    if (rule.models.some((model) => /[*?\p{Cc}]/u.test(model))) {
      return { error: "invalidName", params };
    }
    const models = rule.models.map((name) => name.trim().toLowerCase()).filter(Boolean);
    if (models.length < 1 || models.length > 100) return { error: "invalidModels", params };
    for (const model of models) {
      if (encoder.encode(model).length > 200) return { error: "modelTooLong", params };
      if (modelsSeen.has(model)) return { error: "duplicate", params: { ...params, model } };
      modelsSeen.add(model);
    }
    rules.push({ ...rule, models });
  }
  return { rules };
}
