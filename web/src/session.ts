import { createQueryOptions } from "@connectrpc/connect-query";
import { IdentityService } from "./gen/platform/v1/identity_pb";
import { OAuthAdminService } from "./gen/platform/v1/oauth_admin_pb";
import { platform } from "./lib/platform";

export const sessionOptions = {
  ...createQueryOptions(IdentityService.method.getSession, {}, { transport: platform.transport }),
  retry: false,
  staleTime: 30_000,
};

// 登录页无需会话即可读取已启用的 OIDC 身份源（服务端有意开放该接口）。
export const publicOIDCProvidersOptions = {
  ...createQueryOptions(OAuthAdminService.method.listPublicOIDCProviders, {}, { transport: platform.transport }),
  staleTime: 60_000,
  retry: false,
};
