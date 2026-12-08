# Main configuration
terraform {
  required_version = ">= 1.5"
}

variable "environment" {
  type    = string
  default = "staging"
}

resource "aws_instance" "web" {
  ami           = data.aws_ami.alpine.id
  instance_type = "t3.micro"
  count         = 2
  tags = {
    Name = "web-${var.environment}"
  }
}

output "public_ip" {
  value = aws_instance.web[0].public_ip
}
