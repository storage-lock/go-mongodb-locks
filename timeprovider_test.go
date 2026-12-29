package mongodb_locks

// T4 回归测试：本包此前建立工厂时固定 `NewMongoStorageOptions()/NewMongoStorageOptionsWithURI(...)`，
// 没有任何对外注入时间源的通路。go-mongodb-storage 的 GetTime 优先读服务端时间，
// 读取失败才退回 NTP（未注入时是公共 NTP）——离线/内网环境跑不通公网 NTP 时，
// 兜底时间基准不可控。这里证明：默认不注入、显式注入会透传到 StorageOptions、
// 清缓存后换时间源生效、WithStorageOptions 入口可直接指定时间源与库名/集合名。

import (
	"context"
	"sync"
	"testing"
	"time"

	mongodb_storage "github.com/storage-lock/go-mongodb-storage"
	"github.com/storage-lock/go-storage"
	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type t4FixedProvider struct {
	mu    sync.Mutex
	value time.Time
	calls int
}

func (p *t4FixedProvider) GetTime(ctx context.Context) (time.Time, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	return p.value, nil
}

func (p *t4FixedProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

// t4Setup 清空工厂缓存，并在收尾时再清一次。MongoStorage 是构造桩返回的，
// Close 由工厂 Shutdown 调用，不需要真实 Mongo 客户端。
func t4Setup(t *testing.T) {
	t.Helper()
	_ = ShutdownAllFactories(context.Background())
	t.Cleanup(func() { _ = ShutdownAllFactories(context.Background()) })
}

// t4SwapCtor 替换 client 入口的构造桩，把工厂传给 StorageOptions 的时间源记到 sink。
func t4SwapCtor(t *testing.T, sink *storage.TimeProvider) {
	t.Helper()
	old := newMongoStorageByClient
	newMongoStorageByClient = func(ctx context.Context, options *mongodb_storage.MongoStorageOptions) (*mongodb_storage.MongoStorage, error) {
		if assert.NotNil(t, options) {
			*sink = options.TimeProvider
		}
		return &mongodb_storage.MongoStorage{}, nil
	}
	t.Cleanup(func() { newMongoStorageByClient = old })
}

// t4SwapUriCtor 替换 URI 入口的构造桩。
func t4SwapUriCtor(t *testing.T, sink *storage.TimeProvider) {
	t.Helper()
	old := newMongoStorageByURI
	newMongoStorageByURI = func(ctx context.Context, options *mongodb_storage.MongoStorageOptions) (*mongodb_storage.MongoStorage, error) {
		if assert.NotNil(t, options) {
			*sink = options.TimeProvider
		}
		return &mongodb_storage.MongoStorage{}, nil
	}
	t.Cleanup(func() { newMongoStorageByURI = old })
}

// mongoKey 返回一个可作为 BeanFactory 缓存 key 的客户端对象。
//
// client 入口的工厂持有 NewMongoConnectionManagerFromClient(client)，其 Shutdown
// 会 Disconnect 这个客户端，因此必须用真实（可关的）客户端对象，不能用零值
// &mongo.Client{}。mongo.Connect 是惰性的，指向不存在的端口也不会在构造时报错。
func mongoKey(t *testing.T) *mongo.Client {
	t.Helper()
	c, err := mongo.Connect(context.Background(), options.Client().ApplyURI("mongodb://127.0.0.1:19998"))
	if err != nil {
		t.Fatalf("构造测试用 mongo 客户端失败: %v", err)
	}
	t.Cleanup(func() { _ = c.Disconnect(context.Background()) }) // 重复 Disconnect 无害
	return c
}

func TestT4_TimeProvider_DefaultIsNil(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)

	assert.Nil(t, currentTimeProvider(), "默认不注入：沿用 go-mongodb-storage 的「服务端时间优先、失败退回 NTP」")

	custom := &t4FixedProvider{value: time.Unix(1790000000, 0)}
	SetDefaultTimeProvider(custom)
	assert.Equal(t, custom, currentTimeProvider())

	SetDefaultTimeProvider(nil)
	assert.Nil(t, currentTimeProvider())
}

func TestT4_TimeProvider_ConcurrentSwapIsRaceFree(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = currentTimeProvider()
		}()
		go func(seed int) {
			defer wg.Done()
			SetDefaultTimeProvider(&t4FixedProvider{value: time.Unix(int64(seed), 0)})
		}(i)
	}
	wg.Wait()
	SetDefaultTimeProvider(orig)
}

func TestT4_TimeProvider_PassthroughToStorageOptions(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)
	ctx := context.Background()
	t4Setup(t)
	client := mongoKey(t)

	injected := &t4FixedProvider{value: time.Date(2026, 12, 25, 10, 20, 30, 0, time.UTC)}
	SetDefaultTimeProvider(injected)

	var got storage.TimeProvider
	t4SwapCtor(t, &got)
	factory, err := GetMongoLockFactoryByClient(ctx, client)
	assert.NoError(t, err)
	assert.NotNil(t, factory)
	assert.Equal(t, injected, got, "client 入口必须把 SetDefaultTimeProvider 注入的时间源透传给 MongoStorageOptions")

	var gotUri storage.TimeProvider
	t4SwapUriCtor(t, &gotUri)
	_, err = GetMongoLockFactoryByUri(ctx, "mongodb://127.0.0.1:19998")
	assert.NoError(t, err)
	assert.Equal(t, injected, gotUri, "URI 入口同样必须透传")
}

func TestT4_TimeProvider_DefaultNilIsNotForcedIntoOptions(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)
	ctx := context.Background()
	t4Setup(t)

	SetDefaultTimeProvider(nil)
	got := storage.TimeProvider(&t4FixedProvider{}) // 预置哨兵，证明未被覆盖
	t4SwapCtor(t, &got)
	_, err := GetMongoLockFactoryByClient(ctx, mongoKey(t))
	assert.NoError(t, err)
	assert.Nil(t, got, "默认 nil 时不应把任何时间源塞进 StorageOptions")
}

func TestT4_StorageOptionsEntry_ExplicitOptionsWin(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)
	ctx := context.Background()
	t4Setup(t)

	SetDefaultTimeProvider(nil)
	explicit := &t4FixedProvider{value: time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)}
	var got storage.TimeProvider
	t4SwapCtor(t, &got)
	options := mongodb_storage.NewMongoStorageOptions().
		SetTimeProvider(explicit).
		SetDatabaseName("t4-db").
		SetCollectionName("t4-coll")
	_, err := GetMongoLockFactoryByClientWithStorageOptions(ctx, mongoKey(t), options)
	assert.NoError(t, err)
	assert.Equal(t, explicit, got)
	assert.Equal(t, "t4-db", options.DatabaseName)
	assert.Equal(t, "t4-coll", options.CollectionName)
}

func TestT4_NilClientRejected(t *testing.T) {
	ctx := context.Background()
	_, err := GetMongoLockFactoryByClient(ctx, nil)
	assert.Error(t, err)
	_, err = NewMongoLockByClient(ctx, nil, "x")
	assert.Error(t, err)
	_, err = GetMongoLockFactoryByClientWithStorageOptions(ctx, nil, nil)
	assert.Error(t, err)
}

func TestT4_TimeProvider_CachedFactoryKeepsOldProviderUntilShutdown(t *testing.T) {
	orig := currentTimeProvider()
	defer SetDefaultTimeProvider(orig)
	ctx := context.Background()
	t4Setup(t)
	client := mongoKey(t)

	first := &t4FixedProvider{value: time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)}
	SetDefaultTimeProvider(first)
	var gotFirst storage.TimeProvider
	t4SwapCtor(t, &gotFirst)
	_, err := GetMongoLockFactoryByClient(ctx, client)
	assert.NoError(t, err)
	assert.Equal(t, first, gotFirst)

	second := &t4FixedProvider{value: time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)}
	SetDefaultTimeProvider(second)
	var gotCached storage.TimeProvider
	t4SwapCtor(t, &gotCached)
	_, err = GetMongoLockFactoryByClient(ctx, client)
	assert.NoError(t, err)
	assert.Nil(t, gotCached, "缓存命中不应重建工厂")

	assert.NoError(t, ShutdownAllFactories(ctx))
	var gotNew storage.TimeProvider
	t4SwapCtor(t, &gotNew)
	_, err = GetMongoLockFactoryByClient(ctx, client)
	assert.NoError(t, err)
	assert.Equal(t, second, gotNew)
}

// 说明：这里不追加「用工厂创建的锁，其时间来自注入源」的端到端用例。
// mongodb 的工厂持有的是 *MongoStorage（构造桩的返回类型受签名约束，无法换成内存假存储），
// 而要真正加锁需要可达的 MongoDB；MongoStorage.GetTime 的服务端时间/兜底 NTP 逻辑
// 已由 go-mongodb-storage 自身的测试覆盖，本文件只负责证明「工厂有没有把时间源传下去」。
