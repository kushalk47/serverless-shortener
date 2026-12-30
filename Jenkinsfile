// Declarative pipeline: lint -> test -> build -> plan -> approval -> apply (prod only).
// Assumes agents with Go, make, zip and OpenTofu/Terraform, and a Jenkins credential
// "aws-deploy" (role-based, e.g. via the AWS Credentials plugin) allowed to deploy this stack.
pipeline {
  agent any

  options {
    timestamps()
    disableConcurrentBuilds()   // one pipeline touches state at a time
    timeout(time: 60, unit: 'MINUTES')
    buildDiscarder(logRotator(numToKeepStr: '30'))
  }

  parameters {
    choice(name: 'ENVIRONMENT', choices: ['dev', 'prod'], description: 'Target environment for plan/apply')
  }

  environment {
    GOFLAGS = '-mod=readonly'
    TF_IN_AUTOMATION = '1'
    TF_CLI = 'tofu'
  }

  stages {
    stage('Lint') {
      parallel {
        stage('Go') {
          steps { sh 'make lint' }
        }
        stage('Terraform fmt') {
          steps { sh 'make tf-fmt TF=${TF_CLI}' }
        }
      }
    }

    stage('Test') {
      steps { sh 'make test' }
    }

    stage('Build artifacts') {
      steps {
        sh 'make build'
        archiveArtifacts artifacts: 'dist/*.zip', fingerprint: true
      }
    }

    stage('Terraform validate and plan') {
      steps {
        withCredentials([[$class: 'AmazonWebServicesCredentialsBinding', credentialsId: 'aws-deploy']]) {
          sh '''
            make tf-validate TF=$TF_CLI
            $TF_CLI -chdir=infra init
            $TF_CLI -chdir=infra plan -input=false \
              -var-file=envs/${ENVIRONMENT}.tfvars \
              -var="dist_dir=${WORKSPACE}/dist" \
              -out=tfplan
            $TF_CLI -chdir=infra show -no-color tfplan > plan.txt
          '''
        }
        archiveArtifacts artifacts: 'plan.txt'
        stash name: 'tfplan', includes: 'infra/tfplan'
      }
    }

    stage('Approve prod apply') {
      when {
        allOf {
          branch 'main'
          expression { params.ENVIRONMENT == 'prod' }
        }
      }
      steps {
        timeout(time: 30, unit: 'MINUTES') {
          input message: 'Review plan.txt. Apply to PROD?', ok: 'Apply', submitter: 'release-managers'
        }
      }
    }

    stage('Apply') {
      when {
        allOf {
          branch 'main'
          expression { params.ENVIRONMENT == 'prod' }
        }
      }
      steps {
        withCredentials([[$class: 'AmazonWebServicesCredentialsBinding', credentialsId: 'aws-deploy']]) {
          unstash 'tfplan'
          // Applies the exact plan that was reviewed, nothing re-planned.
          sh '$TF_CLI -chdir=infra init && $TF_CLI -chdir=infra apply -input=false tfplan'
        }
      }
    }
  }

  post {
    always { cleanWs(deleteDirs: true, notFailBuild: true) }
  }
}
