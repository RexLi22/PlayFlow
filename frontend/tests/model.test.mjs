import { test } from 'node:test'
import assert from 'node:assert/strict'
import { cursor, gameOf, mix, num, splitTags, validateEntry } from '../src/model.ts'

test('推荐按来源交替，排除历史页与当前页重复项', () => {
  const games = (...ids) => ids.map((id) => ({ id }))
  assert.deepEqual(mix([games(1, 2, 4, 5), games(1, 3, 2, 7)], games(1)), games(2, 3, 4, 5, 7))
  assert.deepEqual(mix([[], games(6)]), games(6))
})
test('热榜快照及回退游标完整保留', () => {
  const time = '2026-10-01T10:02:00+08:00'
  const page = {
    as_of: 1080,
    next_offset: 12,
    next_latest_id_before: 3,
    next_latest_before: time,
    next_latest_popularity: 0,
  }
  assert.deepEqual(cursor('heat', page), {
    as_of: 1080,
    offset: 12,
    latest_id_before: 3,
    latest_before: time,
    latest_popularity: 0,
  })
  assert.equal(JSON.stringify(cursor('heat', { as_of: 120, next_offset: 10 })), '{"as_of":120,"offset":10}')
})
test('零赞游标及相同发布时间的 ID 游标', () => {
  assert.deepEqual(cursor('likes', { next_likes_count_before: 0, next_id_before: 123 }), {
    likes_count_before: 0,
    id_before: 123,
  })
  for (const key of ['following', 'latest'])
    assert.deepEqual(cursor(key, { next_time: 10, next_id: 42 }), { latest_time: 10, latest_id: 42 })
})
test('与服务端标签提取规则一致，去重并保留纯标签标题', () => {
  const g = gameOf({
    author_id: 2,
    username: '小雨',
    title: '海岸 #竞速',
    description: '漂移 #竞速 #RPG_2 #风',
  })
  assert.deepEqual(g.author, { id: 2, username: '小雨' })
  assert.deepEqual(splitTags(g), { title: '海岸', description: '漂移', tags: ['竞速', 'RPG_2', '风'] })
  assert.equal(splitTags({ title: '#夏天' }).title, '#夏天')
})
test('iframe 仅接受配置资源源站下的版本入口', () => {
  const origin = 'http://127.0.0.1:8081'
  const path = '/games/releases/' + 'a'.repeat(32) + '/index.html'
  assert.equal(validateEntry(origin + path + '?a=1', origin), origin + path + '?a=1')
  for (const bad of [
    origin + path,
    'https://example.com' + path + '?a=1',
    origin + '/index.html?a=1',
    'javascript:void(0)',
  ]) {
    assert.throws(() => validateEntry(bad, origin))
  }
})
test('计数在一万处切换单位', () => {
  assert.equal(num(0), '0')
  assert.equal(num(10000), '1万')
  assert.equal(num(123456), '12.3万')
})
