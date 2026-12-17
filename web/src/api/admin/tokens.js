import request from '@/utils/request'

export const adminGetApiTokenList = (params) => {
  return request({
    url: '/v1/admin/api-tokens',
    method: 'get',
    params
  })
}

export const adminDeleteApiToken = (id) => {
  return request({
    url: `/v1/admin/api-tokens/${id}`,
    method: 'delete'
  })
}

export const adminBatchDeleteApiTokens = (ids) => {
  return request({
    url: '/v1/admin/api-tokens/batch-delete',
    method: 'post',
    data: { ids }
  })
}
