// The platform's OpenNext configuration, used when the repository has none:
// a streaming server function, x86 image optimization (the build host's
// architecture), and the S3 / DynamoDB / SQS cache the stack provides.
import type { OpenNextConfig } from '@opennextjs/aws/types/open-next'

const config: OpenNextConfig = {
  default: {
    override: {
      wrapper: 'aws-lambda-streaming',
      converter: 'aws-apigw-v2',
      incrementalCache: 's3-lite',
      tagCache: 'dynamodb-lite',
      queue: 'sqs-lite',
    },
  },
  imageOptimization: { arch: 'x64' },
  dangerous: { enableCacheInterception: false },
}

export default config
