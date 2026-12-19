terraform {
  required_version = ">= 1.17.3"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 6.75"
    }
  }

  # State is kept outside the repo, in ~/.config/factory/. scripts/aws-tf.sh
  # passes the path at init time, so nothing personal is written here.
  backend "local" {}
}

# Credentials come from the AWS CLI profile named in the settings file
# (AWS_PROFILE), never from these files.
provider "aws" {
  region = var.region

  default_tags {
    tags = {
      Project = "factory"
    }
  }
}
