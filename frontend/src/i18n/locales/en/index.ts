import adminAccessKeys from './adminAccessKeys'
import mcp from './mcp'
import cdkRedeem from './cdkRedeem'
import landing from './landing'
import common from './common'
import dashboard from './dashboard'
import channelMonitorV2 from './channelMonitorV2'
import batchImage from './batchImage'
import imageGeneration from './imageGeneration'
import admin from './admin'
import misc from './misc'

export default {
  adminAccessKeys,
  mcp,
  cdkRedeem,
  ...landing,
  ...common,
  ...dashboard,
  ...channelMonitorV2,
  ...batchImage,
  ...imageGeneration,
  admin,
  ...misc,
}
