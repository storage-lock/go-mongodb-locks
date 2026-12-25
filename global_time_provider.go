package mongodb_locks

import (
	"context"
	"errors"
	"sync"

	"go.mongodb.org/mongo-driver/mongo"

	"github.com/storage-lock/go-storage"
	storage_lock_factory "github.com/storage-lock/go-storage-lock-factory"
)

// MongoDB 能给出服务端时间（hello 命令的 localTime），go-mongodb-storage 的 GetTime
// 优先读服务端时间，失败才退回 NTP（未注入时为公共 NTP）。因此本包默认不注入任何
// 时间源（nil），语义与 storage 自身一致，常见部署无需额外配置。
//
// 但以下场景应调用 SetDefaultTimeProvider 显式注入：
//   - 内网/离线环境跑不通公共 NTP，希望兜底时间源可控（如内网 NTP 或本机时钟）；
//   - 服务端时间读取失败时，不希望时间基准落到不可控的公网 NTP 上。
//
// 注意工厂是按 client/URI 单例缓存的，SetDefaultTimeProvider 只影响之后新建的工厂；
// 已经创建过的工厂要先用 ShutdownAllFactories 关掉再重建。
var (
	defaultTimeProviderMu sync.RWMutex
	defaultTimeProvider   storage.TimeProvider
)

// currentTimeProvider 返回当前生效的默认时间源，并发安全。nil 表示沿用
// go-mongodb-storage 的默认行为（服务端时间优先，失败退回 NTP）。
func currentTimeProvider() storage.TimeProvider {
	defaultTimeProviderMu.RLock()
	defer defaultTimeProviderMu.RUnlock()
	return defaultTimeProvider
}

// SetDefaultTimeProvider 替换本包创建工厂时注入的默认时间源。
// 传 nil 表示恢复默认（不注入）。已经创建过的工厂不会自动切换时间源，
// 需要先 ShutdownAllFactories 再重新创建。
func SetDefaultTimeProvider(provider storage.TimeProvider) {
	defaultTimeProviderMu.Lock()
	defer defaultTimeProviderMu.Unlock()
	defaultTimeProvider = provider
}

// ShutdownAllFactories 关闭并清空本包缓存的所有锁工厂（client 与 URI 两套缓存）。
//
// 用途：更换默认时间源（SetDefaultTimeProvider）、更换客户端/URI 之后重建工厂。
//
// 只报告「真实存在的工厂」关闭时的错误：BeanFactory 会缓存初始化失败的 bean
// （Factory 为 nil，Err 为当初的初始化错误），这些历史错误与本次关闭无关。
func ShutdownAllFactories(ctx context.Context) error {
	var errs []error
	{
		live := map[*mongo.Client]struct{}{}
		clientStorageLockFactoryBeanFactory.VisitBeanMap(func(beanMap map[*mongo.Client]*storage_lock_factory.Bean[*mongo.Client]) {
			for key, bean := range beanMap {
				if bean.Factory != nil {
					live[key] = struct{}{}
				}
			}
		})
		for key, err := range clientStorageLockFactoryBeanFactory.ShutdownAll(ctx) {
			if err == nil {
				continue
			}
			if _, ok := live[key]; ok {
				errs = append(errs, err)
			}
		}
	}
	{
		live := map[string]struct{}{}
		uriStorageLockFactoryBeanFactory.VisitBeanMap(func(beanMap map[string]*storage_lock_factory.Bean[*mongo.Client]) {
			for key, bean := range beanMap {
				if bean.Factory != nil {
					live[key] = struct{}{}
				}
			}
		})
		for key, err := range uriStorageLockFactoryBeanFactory.ShutdownAll(ctx) {
			if err == nil {
				continue
			}
			if _, ok := live[key]; ok {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}
