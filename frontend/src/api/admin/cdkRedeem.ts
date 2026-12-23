/**
 * Admin API for CDK Redemption Center configuration and connectivity testing.
 * Uses the authenticated apiClient (supports TOTP Step-Up via useStepUp()).
 */

import { apiClient } from '../client'

export interface CDKRedeemAdminConfig {
  enabled: boolean
  api_base_url: string
  api_key_configured: boolean
  api_key_masked: string
}

export interface CDKRedeemAdminConfigUpdate {
  enabled: boolean
  api_base_url?: string
  api_key?: string
  clear_api_key?: boolean
}

export interface CDKRedeemAdminTestRequest {
  api_base_url?: string
  api_key?: string
}

export interface CDKRedeemAdminTestResult {
  ok: boolean
  name?: string
  enabled?: boolean
  scopes?: string[]
  rpm?: number
  ip_allowlist?: string[]
  expires_at?: string | null
}

export const cdkRedeemAdminAPI = {
  async getConfig(): Promise<CDKRedeemAdminConfig> {
    const { data } = await apiClient.get<CDKRedeemAdminConfig>('/admin/cdk-redeem/config')
    return data
  },

  async updateConfig(payload: CDKRedeemAdminConfigUpdate): Promise<CDKRedeemAdminConfig> {
    const { data } = await apiClient.put<CDKRedeemAdminConfig>('/admin/cdk-redeem/config', payload)
    return data
  },

  async testConnection(payload?: CDKRedeemAdminTestRequest): Promise<CDKRedeemAdminTestResult> {
    const { data } = await apiClient.post<CDKRedeemAdminTestResult>(
      '/admin/cdk-redeem/test',
      payload ?? {},
    )
    return data
  },
}

export default cdkRedeemAdminAPI
