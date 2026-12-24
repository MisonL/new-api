import { useTranslation } from 'react-i18next'
import { useAuthStore } from '@/stores/auth-store'
import { Markdown } from '@/components/ui/markdown'
import { Skeleton } from '@/components/ui/skeleton'
import { PublicLayout } from '@/components/layout'
import { Footer } from '@/components/layout/components/footer'
import { CTA, Features, Hero, HowItWorks, Stats } from './components'
import { useHomePageContent } from './hooks'

export function Home() {
  const { t } = useTranslation()
  const { auth } = useAuthStore()
  const isAuthenticated = !!auth.user
  const { content, isUrl, renderMode } = useHomePageContent()

  if (renderMode === 'pending') {
    return (
      <PublicLayout showMainContainer={false}>
        <main className='overflow-x-hidden'>
          <div aria-busy='true' className='container mx-auto space-y-6 py-16'>
            <Skeleton className='h-12 w-2/3 max-w-xl' />
            <Skeleton className='h-5 w-1/2 max-w-lg' />
            <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
              <Skeleton className='h-24' />
              <Skeleton className='h-24' />
              <Skeleton className='h-24' />
              <Skeleton className='h-24' />
            </div>
            <Skeleton className='h-5 w-3/4' />
          </div>
        </main>
      </PublicLayout>
    )
  }

  if (content) {
    return (
      <PublicLayout showMainContainer={false}>
        <main className='overflow-x-hidden'>
          {isUrl ? (
            <iframe
              src={content}
              className='h-screen w-full border-none'
              title={t('Custom Home Page')}
            />
          ) : (
            <div className='container mx-auto py-8'>
              <Markdown className='custom-home-content'>{content}</Markdown>
            </div>
          )}
        </main>
      </PublicLayout>
    )
  }

  return (
    <PublicLayout showMainContainer={false}>
      <Hero isAuthenticated={isAuthenticated} />
      <Stats />
      <Features />
      <HowItWorks />
      <CTA isAuthenticated={isAuthenticated} />
      <Footer />
    </PublicLayout>
  )
}
